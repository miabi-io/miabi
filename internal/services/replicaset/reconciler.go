// Copyright (c) 2026 Jonas Kaninda.
//
// This file is part of Miabi.
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package replicaset

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/node"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/gorm"
)

const (
	resyncEvery    = 15 * time.Second
	orphansEvery   = 5 * time.Minute
	settleKicks    = time.Second
	passTimeout    = 10 * time.Minute
	appsAtOnce     = 8
	firstBackoff   = 10 * time.Second
	maxBackoff     = 5 * time.Minute
	stableAfter    = 10 * time.Minute
	moveAfter      = 3
	drainWait      = 5 * time.Second
	movesPerMinute = 10
)

// Runtime starts and removes replica containers. Implemented by worker.DeployHandler.
type Runtime interface {
	StartReplica(ctx context.Context, app *models.Application, rel *models.Release, rep *models.AppReplica, avoid ...uint) error
	RetireReplicas(app *models.Application, reps []models.AppReplica)
}

// Lock is the per-app deploy lock, so a rollout and the reconciler never touch one app together.
type Lock interface {
	Acquire(ctx context.Context, appID uint) (ok bool, release func(), err error)
}

type Routes interface {
	SyncRoute(ctx context.Context, appID uint) error
}

type Recorder interface {
	Record(ev *models.AppEvent)
}

type Picker interface {
	Pick(ctx context.Context, app *models.Application, image string, avoid ...uint) (uint, error)
}

type Config struct {
	Apps     *repositories.ApplicationRepository
	Releases *repositories.ReleaseRepository
	Replicas *repositories.AppReplicaRepository
	Servers  *repositories.ServerRepository
	Clients  Clients
	Picker   Picker
	Runtime  Runtime
	Lock     Lock
	Routes   Routes
	Events   Recorder
	// LostAfter is how long a node may be unreachable before its replicas are replaced.
	LostAfter time.Duration
}

// Reconciler keeps the replicas of every replicated app at their desired count; it never writes that count.
type Reconciler struct {
	Config
	now   func() time.Time
	kicks chan uint
	slots chan struct{}

	mu     sync.Mutex
	moves  map[uint][]time.Time
	active map[uint]bool
}

func NewReconciler(cfg Config) *Reconciler {
	return &Reconciler{Config: cfg, now: time.Now, kicks: make(chan uint, 256),
		slots: make(chan struct{}, appsAtOnce), moves: map[uint][]time.Time{}, active: map[uint]bool{}}
}

// Kick asks for an early look at one app, or at all of them for 0; a full queue is caught by the next resync.
func (r *Reconciler) Kick(appID uint) {
	select {
	case r.kicks <- appID:
	default:
	}
}

// Run blocks until ctx ends; it must run on the leader only.
func (r *Reconciler) Run(ctx context.Context) {
	resync := time.NewTicker(resyncEvery)
	defer resync.Stop()
	orphans := time.NewTicker(orphansEvery)
	defer orphans.Stop()
	settle := time.NewTimer(0)
	defer settle.Stop()
	due := map[uint]bool{0: true}
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-r.kicks:
			if len(due) == 0 {
				settle.Reset(settleKicks)
			}
			due[id] = true
		case <-resync.C:
			r.pass(ctx, nil)
			due = map[uint]bool{}
		case <-orphans.C:
			r.removeOrphans(ctx)
		case <-settle.C:
			ids := due
			due = map[uint]bool{}
			if len(ids) > 0 {
				r.pass(ctx, ids)
			}
		}
	}
}

func (r *Reconciler) pass(ctx context.Context, only map[uint]bool) {
	ids, err := r.Replicas.ManagedAppIDs()
	if err != nil {
		logger.Warn("replica reconciler could not list its apps", "error", err)
		return
	}
	for _, id := range ids {
		if len(only) > 0 && !only[0] && !only[id] {
			continue
		}
		// Not waited for: one app's slow start must not delay the repair of another.
		if !r.claim(id) {
			continue
		}
		go func() {
			defer r.unclaim(id)
			r.slots <- struct{}{}
			defer func() { <-r.slots }()
			actx, cancel := context.WithTimeout(ctx, passTimeout)
			defer cancel()
			r.Reconcile(actx, id)
		}()
	}
}

func (r *Reconciler) claim(appID uint) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active[appID] {
		return false
	}
	r.active[appID] = true
	return true
}

func (r *Reconciler) unclaim(appID uint) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.active, appID)
}

type group struct {
	rel    *models.Release
	count  int
	canary bool
}

// Reconcile brings one app's replicas to what its releases ask for; a deploy in progress keeps it away.
func (r *Reconciler) Reconcile(ctx context.Context, appID uint) {
	ok, release, err := r.Lock.Acquire(ctx, appID)
	if err != nil || !ok {
		return
	}
	defer release()
	app, err := r.Apps.FindByID(appID)
	if err != nil || app.Status == models.AppStatusDeleting || app.Status == models.AppStatusStopping {
		return
	}
	groups, err := r.groups(app)
	if err != nil {
		logger.Warn("replica reconciler could not read an app's releases", "app", appID, "error", err)
		return
	}
	rows, err := r.Replicas.ListByApp(appID)
	if err != nil {
		logger.Warn("replica reconciler could not read an app's replicas", "app", appID, "error", err)
		return
	}
	nodes, err := r.nodesByID()
	if err != nil {
		return
	}
	byDeployment := map[uint][]models.AppReplica{}
	var leaving []models.AppReplica
	for _, rep := range rows {
		_, wanted := groups[rep.DeploymentID]
		switch {
		case rep.DesiredState == models.ReplicaDesiredShutdown:
			// Its gateway may still be sending it requests that were in flight when it was marked.
			if r.now().Sub(rep.UpdatedAt) >= drainWait {
				r.finishShutdown(app, rep, nodes)
			}
		case !wanted:
			leaving = append(leaving, rep)
		default:
			byDeployment[rep.DeploymentID] = append(byDeployment[rep.DeploymentID], rep)
		}
	}
	if len(leaving) > 0 {
		r.Runtime.RetireReplicas(app, leaving)
	}
	if app.Status.StopIntended() {
		r.keepStopped(ctx, app, byDeployment)
		return
	}
	for id, g := range groups {
		r.reconcileGroup(ctx, app, g, byDeployment[id], nodes)
	}
}

func (r *Reconciler) groups(app *models.Application) (map[uint]group, error) {
	out := map[uint]group{}
	// Not read from app.RuntimeKind: replicas keep serving until the service they are switching to is released.
	rel, err := r.Releases.FindActive(app.ID)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
	case err != nil:
		return nil, err
	case rel.Replicated:
		out[rel.DeploymentID] = group{rel: rel, count: max(app.Replicas, 1)}
	}
	if app.CanaryReleaseID == nil {
		return out, nil
	}
	canary, err := r.Releases.FindByID(*app.CanaryReleaseID)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
	case err != nil:
		return nil, err
	case canary.Replicated:
		out[canary.DeploymentID] = group{rel: canary, count: app.CanaryReplicas(), canary: true}
	}
	return out, nil
}

func (r *Reconciler) nodesByID() (map[uint]*models.Server, error) {
	list, err := r.Servers.List()
	if err != nil {
		return nil, err
	}
	out := make(map[uint]*models.Server, len(list))
	for i := range list {
		out[list[i].ID] = &list[i]
	}
	return out, nil
}

func (r *Reconciler) finishShutdown(app *models.Application, rep models.AppReplica, nodes map[uint]*models.Server) {
	if rep.ServerID != nil && nodes[*rep.ServerID] == nil {
		_ = r.Replicas.Delete(rep.ID)
		return
	}
	if rep.ServerID != nil {
		if _, err := r.Clients.For(*rep.ServerID); err != nil {
			return
		}
	}
	r.Runtime.RetireReplicas(app, []models.AppReplica{rep})
}

func (r *Reconciler) keepStopped(ctx context.Context, app *models.Application, rows map[uint][]models.AppReplica) {
	for _, reps := range rows {
		for i := range reps {
			rep := &reps[i]
			if rep.State == models.ReplicaStopped || rep.ServerID == nil || rep.ContainerID == "" {
				continue
			}
			dc, err := r.Clients.For(*rep.ServerID)
			if err != nil {
				continue
			}
			if err := dc.StopContainer(ctx, rep.ContainerID, 10); err == nil || errors.Is(err, docker.ErrNotFound) {
				_ = r.Replicas.Set(rep.ID, map[string]any{"state": models.ReplicaStopped, "message": "", "unreachable_since": nil})
			}
		}
	}
}

func (r *Reconciler) reconcileGroup(ctx context.Context, app *models.Application, g group, reps []models.AppReplica, nodes map[uint]*models.Server) {
	bySlot := map[int]*models.AppReplica{}
	var extra []models.AppReplica
	for i := range reps {
		if reps[i].Slot >= g.count {
			extra = append(extra, reps[i])
			continue
		}
		bySlot[reps[i].Slot] = &reps[i]
	}
	// All are observed before any is repaired, so a slow start never delays taking a dead one out of the gateway.
	changed := false
	for _, rep := range bySlot {
		changed = r.observe(ctx, rep, nodes) || changed
	}
	if changed {
		r.sync(ctx, app.ID)
	}
	if len(extra) > 0 {
		r.Runtime.RetireReplicas(app, extra)
	}
	for slot := range g.count {
		if ctx.Err() != nil {
			return
		}
		rep := bySlot[slot]
		if rep == nil {
			r.create(ctx, app, g, slot, nil)
			continue
		}
		r.repair(ctx, app, g, rep, nodes)
	}
	if app.Status == models.AppStatusFailed && !g.canary {
		if live, err := r.Replicas.ListByDeployment(g.rel.DeploymentID); err == nil {
			for i := range live {
				if live[i].Serving() {
					_ = r.Apps.SetStatus(app.ID, models.AppStatusRunning)
					break
				}
			}
		}
	}
}

// observe records what the replica's container is doing and reports whether the gateway's backends changed.
func (r *Reconciler) observe(ctx context.Context, rep *models.AppReplica, nodes map[uint]*models.Server) bool {
	if rep.ServerID == nil {
		return false
	}
	was := rep.Serving()
	set := func(state models.ReplicaState, message string, cols map[string]any) {
		if rep.State == state && rep.Message == message && len(cols) == 0 {
			return
		}
		if cols == nil {
			cols = map[string]any{}
		}
		cols["state"], cols["message"] = state, message
		rep.State, rep.Message = state, message
		if err := r.Replicas.Set(rep.ID, cols); err != nil {
			logger.Warn("could not record a replica's state", "replica", rep.ID, "error", err)
		}
	}
	unreachable := func(err error) {
		if rep.UnreachableSince == nil {
			since := r.now()
			rep.UnreachableSince = &since
			_ = r.Replicas.Set(rep.ID, map[string]any{"unreachable_since": since})
		}
		if r.lost(rep) {
			// Unhealthy, not gone: with no replica elsewhere the gateway should still try a node only Miabi cannot reach.
			set(models.ReplicaUnhealthy, "node "+nodeLabel(nodes, *rep.ServerID)+" is unreachable: "+err.Error(), nil)
		}
	}
	dc, err := r.Clients.For(*rep.ServerID)
	if err != nil {
		unreachable(err)
		return was != rep.Serving()
	}
	if rep.ContainerID == "" {
		if rep.State != models.ReplicaPending {
			set(models.ReplicaFailed, firstNonEmpty(rep.Message, "no container was started"), nil)
		}
		return was != rep.Serving()
	}
	ictx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, err := dc.InspectContainer(ictx, rep.ContainerID)
	if err != nil && !errors.Is(err, docker.ErrNotFound) {
		unreachable(err)
		return was != rep.Serving()
	}
	cols := map[string]any{}
	if rep.UnreachableSince != nil {
		rep.UnreachableSince = nil
		cols["unreachable_since"] = nil
	}
	switch {
	case err != nil:
		rep.ContainerID = ""
		cols["container_id"] = ""
		set(models.ReplicaFailed, "its container was removed", cols)
	case c.State == "running" && !c.Restarting && c.Health == "unhealthy":
		set(models.ReplicaUnhealthy, "its healthcheck fails", cols)
	case c.State == "running" && !c.Restarting && c.Health == "starting":
		set(models.ReplicaStarting, "waiting for its healthcheck", cols)
	case c.State == "running" && !c.Restarting:
		if rep.Failures > 0 && startedBefore(c.StartedAt, r.now().Add(-stableAfter)) {
			rep.Failures, rep.NextAttemptAt = 0, nil
			cols["failures"], cols["next_attempt_at"] = 0, nil
		}
		set(models.ReplicaRunning, "", cols)
	case c.Restarting || c.State == "restarting":
		code := c.ExitCode
		if rep.LastExitCode == nil || *rep.LastExitCode != code {
			rep.LastExitCode = &code
			cols["last_exit_code"] = code
		}
		set(models.ReplicaFailed, fmt.Sprintf("its container keeps exiting (code %d); Docker restarts it", code), cols)
	default:
		code := c.ExitCode
		if rep.LastExitCode == nil || *rep.LastExitCode != code {
			rep.LastExitCode = &code
			cols["last_exit_code"] = code
		}
		set(models.ReplicaFailed, fmt.Sprintf("its container is %s (code %d)", c.State, code), cols)
	}
	return was != rep.Serving()
}

func (r *Reconciler) lost(rep *models.AppReplica) bool {
	return rep.UnreachableSince != nil && r.now().Sub(*rep.UnreachableSince) >= r.LostAfter
}

func (r *Reconciler) repair(ctx context.Context, app *models.Application, g group, rep *models.AppReplica, nodes map[uint]*models.Server) {
	if rep.ServerID == nil {
		r.start(ctx, app, g, rep)
		return
	}
	srv := nodes[*rep.ServerID]
	switch {
	case srv == nil || r.lost(rep):
		r.replaceLost(ctx, app, g, rep, nodeLabel(nodes, *rep.ServerID), srv == nil)
		return
	case rep.UnreachableSince != nil:
		return
	case srv.Draining:
		r.moveOff(ctx, app, g, rep, srv)
		return
	}
	if rep.State != models.ReplicaFailed && rep.State != models.ReplicaUnhealthy {
		return
	}
	if rep.NextAttemptAt != nil && r.now().Before(*rep.NextAttemptAt) {
		return
	}
	if rep.ContainerID == "" || rep.Failures >= moveAfter {
		r.relaunch(ctx, app, g, rep)
		return
	}
	r.restart(ctx, rep)
}

// backoff charges one more attempt before it is made, so a crash halfway never retries in a tight loop.
func (r *Reconciler) backoff(rep *models.AppReplica) {
	rep.Failures++
	rep.Restarts++
	next := r.now().Add(backoffFor(rep.Failures))
	rep.NextAttemptAt = &next
	_ = r.Replicas.Set(rep.ID, map[string]any{"failures": rep.Failures, "restarts": rep.Restarts, "next_attempt_at": next})
}

func backoffFor(failures int) time.Duration {
	d := firstBackoff
	for range min(failures, 10) - 1 {
		d *= 2
	}
	return min(d, maxBackoff)
}

func (r *Reconciler) restart(ctx context.Context, rep *models.AppReplica) {
	dc, err := r.Clients.For(*rep.ServerID)
	if err != nil {
		return
	}
	c, err := dc.InspectContainer(ctx, rep.ContainerID)
	if err != nil || c.Restarting || c.State == "restarting" {
		return
	}
	r.backoff(rep)
	if c.State == "running" {
		err = dc.RestartContainer(ctx, rep.ContainerID, 10)
	} else {
		err = dc.StartContainer(ctx, rep.ContainerID)
	}
	if err != nil {
		_ = r.Replicas.Set(rep.ID, map[string]any{"message": "restart failed: " + err.Error()})
		return
	}
	logger.Info("replica restarted", "app", rep.ApplicationID, "replica", rep.ID, "attempt", rep.Failures)
	_ = r.Replicas.Set(rep.ID, map[string]any{"state": models.ReplicaStarting, "message": ""})
	r.Kick(rep.ApplicationID)
}

func (r *Reconciler) relaunch(ctx context.Context, app *models.Application, g group, rep *models.AppReplica) {
	var avoid []uint
	if rep.ContainerID != "" {
		dc, err := r.Clients.For(*rep.ServerID)
		if err != nil {
			return
		}
		if err := dc.RemoveContainer(ctx, rep.ContainerID, true); err != nil && !errors.Is(err, docker.ErrNotFound) {
			return
		}
		_ = r.Replicas.Set(rep.ID, map[string]any{"container_id": ""})
		rep.ContainerID = ""
		avoid = append(avoid, *rep.ServerID)
	}
	r.start(ctx, app, g, rep, avoid...)
}

func (r *Reconciler) create(ctx context.Context, app *models.Application, g group, slot int, from *models.AppReplica) bool {
	rep := &models.AppReplica{
		WorkspaceID: app.WorkspaceID, ApplicationID: app.ID, DeploymentID: g.rel.DeploymentID, Slot: slot, Canary: g.canary,
		DesiredState: models.ReplicaDesiredRunning, State: models.ReplicaPending,
	}
	if from != nil {
		rep.Restarts = from.Restarts
	}
	if err := r.Replicas.Create(rep); err != nil {
		logger.Warn("could not record a new replica", "app", app.ID, "slot", slot, "error", err)
		return false
	}
	return r.start(ctx, app, g, rep)
}

func (r *Reconciler) start(ctx context.Context, app *models.Application, g group, rep *models.AppReplica, avoid ...uint) bool {
	if rep.NextAttemptAt != nil && r.now().Before(*rep.NextAttemptAt) {
		return false
	}
	before := rep.Message
	if err := r.Runtime.StartReplica(ctx, app, g.rel, rep, avoid...); err != nil {
		r.backoff(rep)
		if rep.Message != before {
			r.record(app, models.EventReplicaFailed, models.SeverityWarning, fmt.Sprintf("Replica %d could not start: %s", rep.Slot+1, err))
		}
		return false
	}
	logger.Info("replica started", "app", app.ID, "replica", rep.ID, "node", *rep.ServerID)
	r.sync(ctx, app.ID)
	return true
}

func (r *Reconciler) allowMove(app *models.Application) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	cutoff := r.now().Add(-time.Minute)
	recent := r.moves[app.ClusterID][:0]
	for _, t := range r.moves[app.ClusterID] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	if len(recent) >= movesPerMinute {
		r.moves[app.ClusterID] = recent
		return false
	}
	r.moves[app.ClusterID] = append(recent, r.now())
	return true
}

const movesPaused = "waiting: too many replicas are being moved in this location at once"

// replaceLost leaves the old row to be cleaned up when its node returns, since the container may still be running there.
func (r *Reconciler) replaceLost(ctx context.Context, app *models.Application, g group, rep *models.AppReplica, from string, gone bool) {
	target, err := r.Picker.Pick(ctx, app, g.rel.Image, *rep.ServerID)
	if err != nil || target == *rep.ServerID {
		if err != nil && !gone {
			r.note(rep, "node "+from+" is unreachable and "+err.Error())
		}
		return
	}
	if !r.allowMove(app) {
		r.note(rep, movesPaused)
		return
	}
	if err := r.Replicas.Set(rep.ID, map[string]any{
		"desired_state": models.ReplicaDesiredShutdown, "state": models.ReplicaLost, "message": "node " + from + " was lost",
	}); err != nil {
		return
	}
	r.record(app, models.EventReplicaRescheduled, models.SeverityWarning,
		fmt.Sprintf("Replica %d is moved: node %s is unreachable", rep.Slot+1, from))
	r.create(ctx, app, g, rep.Slot, rep)
}

// moveOff starts the replacement first, so draining a node never lowers the app's capacity.
func (r *Reconciler) moveOff(ctx context.Context, app *models.Application, g group, rep *models.AppReplica, srv *models.Server) {
	target, err := r.Picker.Pick(ctx, app, g.rel.Image, srv.ID)
	if err != nil || target == srv.ID {
		reason := "no other node fits"
		if err != nil {
			reason = err.Error()
		}
		r.note(rep, "node "+srv.Label()+" is draining but "+reason)
		return
	}
	if !r.allowMove(app) {
		r.note(rep, movesPaused)
		return
	}
	next := &models.AppReplica{
		WorkspaceID: app.WorkspaceID, ApplicationID: app.ID, DeploymentID: g.rel.DeploymentID, Canary: g.canary,
		// A free slot until the old replica gives its own up: only one live replica may hold a slot.
		Slot: rep.Slot + models.MaxServiceReplicas, DesiredState: models.ReplicaDesiredRunning, State: models.ReplicaPending, Restarts: rep.Restarts,
	}
	if err := r.Replicas.Create(next); err != nil {
		return
	}
	next.Slot = rep.Slot
	if err := r.Runtime.StartReplica(ctx, app, g.rel, next, srv.ID); err != nil {
		r.note(rep, "node "+srv.Label()+" is draining but the replacement did not start: "+err.Error())
		r.Runtime.RetireReplicas(app, []models.AppReplica{*next})
		return
	}
	r.sync(ctx, app.ID)
	r.Runtime.RetireReplicas(app, []models.AppReplica{*rep})
	_ = r.Replicas.Set(next.ID, map[string]any{"slot": rep.Slot})
	r.record(app, models.EventReplicaRescheduled, models.SeverityInfo,
		fmt.Sprintf("Replica %d moved off %s, which is draining", rep.Slot+1, srv.Label()))
}

func (r *Reconciler) note(rep *models.AppReplica, message string) {
	if rep.Message != message {
		rep.Message = message
		_ = r.Replicas.Set(rep.ID, map[string]any{"message": message})
	}
}

func (r *Reconciler) sync(ctx context.Context, appID uint) {
	if r.Routes == nil {
		return
	}
	if err := r.Routes.SyncRoute(ctx, appID); err != nil {
		logger.Warn("route sync after a replica change failed", "app", appID, "error", err)
	}
}

func (r *Reconciler) record(app *models.Application, t models.AppEventType, sev models.AppEventSeverity, message string) {
	if r.Events == nil {
		return
	}
	r.Events.Record(&models.AppEvent{WorkspaceID: app.WorkspaceID, SubjectType: models.SubjectApp, ApplicationID: app.ID, Type: t, Severity: sev, Message: message})
}

// removeOrphans removes replica containers whose row is gone, only when the app they name is this platform's own.
func (r *Reconciler) removeOrphans(ctx context.Context) {
	servers, err := r.Servers.List()
	if err != nil {
		return
	}
	for i := range servers {
		dc, err := r.Clients.For(servers[i].ID)
		if err != nil {
			continue
		}
		lctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		list, err := dc.ListContainers(lctx, true)
		cancel()
		if err != nil {
			continue
		}
		for _, c := range list {
			uid := c.Labels[docker.LabelReplica]
			if uid == "" {
				continue
			}
			if known, err := r.Replicas.ExistsUID(uid); err != nil || known || !r.ownsContainer(c) {
				continue
			}
			logger.Info("removing a replica container no row tracks", "container", c.ID, "node", servers[i].ID)
			_ = dc.StopContainer(ctx, c.ID, 10)
			_ = dc.RemoveContainer(ctx, c.ID, true)
		}
	}
}

// Another Miabi on the same engine numbers its apps alike, so the random part of the alias decides.
func (r *Reconciler) ownsContainer(c docker.Container) bool {
	id, err := strconv.ParseUint(c.Labels[docker.LabelApp], 10, 64)
	if err != nil {
		return false
	}
	app, err := r.Apps.FindByID(uint(id))
	if err != nil {
		return false
	}
	for _, name := range c.Names {
		if strings.HasPrefix(strings.TrimPrefix(name, "/"), node.AppAlias(app)+"-r") {
			return true
		}
	}
	return false
}

func nodeLabel(nodes map[uint]*models.Server, id uint) string {
	if s := nodes[id]; s != nil {
		return s.Label()
	}
	return fmt.Sprintf("%d", id)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func startedBefore(at string, t time.Time) bool {
	started, err := time.Parse(time.RFC3339Nano, at)
	return err == nil && started.Before(t)
}
