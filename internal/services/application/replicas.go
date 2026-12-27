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

package application

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/quota"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

var (
	ErrHostBindReplicated = errors.New("an app with several container replicas cannot mount a host path: replicas run on different nodes")
	ErrPortsReplicated    = errors.New("an app with several container replicas cannot publish a host port: every replica would claim the same one")
	ErrReplicaNotFound    = errors.New("replica not found")
)

// SetReplicas wires the container replicas Miabi places itself; kick asks the reconciler to look at an app now.
func (s *Service) SetReplicas(r *repositories.AppReplicaRepository, kick func(appID uint)) {
	s.replicas, s.kickReplicas = r, kick
}

func (s *Service) kick(appID uint) {
	if s.kickReplicas != nil {
		s.kickReplicas(appID)
	}
}

// replicatedRelease is the active release when its containers are replica rows, which outlives a scale down to one.
func (s *Service) replicatedRelease(app *models.Application) *models.Release {
	if s.replicas == nil || app.RuntimeKind == models.RuntimeService {
		return nil
	}
	rel, err := s.releases.FindActive(app.ID)
	if err != nil || !rel.Replicated {
		return nil
	}
	return rel
}

func (s *Service) replicaEngine(app *models.Application, rep *models.AppReplica) docker.Client {
	if rep.ServerID == nil {
		return docker.Offline(ErrNoActiveContainer)
	}
	placed := *app
	placed.ServerID = *rep.ServerID
	return s.eng(&placed)
}

// Replicas lists the app's replicas, canary included, with the node and release each one runs.
func (s *Service) Replicas(app *models.Application) ([]models.AppReplica, error) {
	if s.replicas == nil {
		return []models.AppReplica{}, nil
	}
	rows, err := s.replicas.ListByApp(app.ID)
	if err != nil {
		return nil, err
	}
	versions := map[uint]int{}
	if rels, err := s.releases.ListByApp(app.ID); err == nil {
		for i := range rels {
			versions[rels[i].DeploymentID] = rels[i].Version
		}
	}
	names := map[uint]string{}
	for i := range rows {
		rows[i].Release = versions[rows[i].DeploymentID]
		// A replica replacing one on a draining node holds a temporary slot above every real one.
		rows[i].Slot %= models.MaxServiceReplicas
		if rows[i].ServerID == nil || s.serverInfo == nil {
			continue
		}
		id := *rows[i].ServerID
		if _, ok := names[id]; !ok {
			names[id] = ""
			if srv, err := s.serverInfo.Get(id); err == nil {
				names[id] = srv.Label()
			}
		}
		rows[i].NodeName = names[id]
	}
	return rows, nil
}

// pickReplica returns the asked replica, or for 0 a running stable one.
func (s *Service) pickReplica(app *models.Application, id uint) (*models.AppReplica, error) {
	if id != 0 {
		if s.replicas == nil {
			return nil, ErrReplicaNotFound
		}
		rep, err := s.replicas.FindInApp(app.ID, id)
		if err != nil || rep.ContainerID == "" {
			return nil, ErrReplicaNotFound
		}
		return rep, nil
	}
	rows, err := s.replicas.ListByApp(app.ID)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if !rows[i].Canary && rows[i].Serving() {
			return &rows[i], nil
		}
	}
	return nil, ErrNoActiveContainer
}

func (s *Service) eachReplica(ctx context.Context, app *models.Application, fn func(docker.Client, *models.AppReplica) error) error {
	rows, err := s.replicas.ListByApp(app.ID)
	if err != nil {
		return err
	}
	var first error
	for i := range rows {
		if rows[i].ContainerID == "" || rows[i].DesiredState != models.ReplicaDesiredRunning {
			continue
		}
		if err := fn(s.replicaEngine(app, &rows[i]), &rows[i]); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (s *Service) stopReplicas(ctx context.Context, app *models.Application) error {
	return s.eachReplica(ctx, app, func(dc docker.Client, rep *models.AppReplica) error {
		// A node that is away is handled by the reconciler once it returns, so it must not block the stop.
		if err := dc.StopContainer(ctx, rep.ContainerID, 10); err != nil && !errors.Is(err, docker.ErrNotFound) {
			return s.replicas.Set(rep.ID, map[string]any{"state": models.ReplicaLost, "message": err.Error()})
		}
		return s.replicas.Set(rep.ID, map[string]any{"state": models.ReplicaStopped, "message": "", "next_attempt_at": nil})
	})
}

func (s *Service) startReplicas(ctx context.Context, app *models.Application) error {
	started := 0
	_ = s.eachReplica(ctx, app, func(dc docker.Client, rep *models.AppReplica) error {
		if err := dc.StartContainer(ctx, rep.ContainerID); err != nil {
			return err
		}
		started++
		return s.replicas.Set(rep.ID, map[string]any{"state": models.ReplicaRunning, "message": ""})
	})
	_ = s.apps.SetStatus(app.ID, models.AppStatusRunning)
	if s.routeSync != nil {
		_ = s.routeSync.SyncRoute(ctx, app.ID)
	}
	// Whatever did not start is started or replaced by the reconciler.
	s.kick(app.ID)
	if started == 0 {
		return ErrNoActiveContainer
	}
	return nil
}

func (s *Service) removeReplicas(ctx context.Context, app *models.Application) {
	if s.replicas == nil {
		return
	}
	rows, err := s.replicas.ListByApp(app.ID)
	if err != nil {
		return
	}
	for i := range rows {
		if rows[i].ContainerID == "" {
			continue
		}
		dc := s.replicaEngine(app, &rows[i])
		_ = dc.StopContainer(ctx, rows[i].ContainerID, 10)
		_ = dc.RemoveContainer(ctx, rows[i].ContainerID, true)
	}
}

// retireCanaryReplicas hides them from the gateway first; the reconciler removes the containers.
func (s *Service) retireCanaryReplicas(app *models.Application, deploymentID uint) {
	if s.replicas == nil {
		return
	}
	rows, err := s.replicas.ListByDeployment(deploymentID)
	if err != nil {
		return
	}
	for i := range rows {
		_ = s.replicas.Set(rows[i].ID, map[string]any{"desired_state": models.ReplicaDesiredShutdown})
	}
	s.kick(app.ID)
}

func (s *Service) scaleContainers(app *models.Application, replicas int) error {
	next := *app
	next.Replicas = replicas
	if err := s.validateReplicas(&next, app); err != nil {
		return err
	}
	if err := s.checkCompute(&next, replicas); err != nil {
		return err
	}
	if err := s.checkGPUReplicas(&next); err != nil {
		return err
	}
	rel, _ := s.releases.FindActive(app.ID)
	if err := s.apps.SetReplicas(app.ID, replicas); err != nil {
		return err
	}
	app.Replicas = replicas
	s.emit(app, models.EventSettingsUpdated, fmt.Sprintf("Scaled to %d replica(s)", replicas))
	switch {
	case rel == nil:
		return nil // applied by the first deploy
	case rel.Replicated:
		s.kick(app.ID)
		return nil
	case replicas == 1 || app.Status.StopIntended():
		return nil
	}
	// A single container has no replica of its own to add to, so the first scale-out is a rollout of the same image.
	_, err := s.enqueue(app.ID, app.ServerID, rel.Image, "scale", app.RegistryID, models.DeployRolling, false, nil)
	return err
}

func (s *Service) checkGPUReplicas(app *models.Application) error {
	if app.GPUCount <= 0 || s.quota == nil {
		return nil
	}
	return s.quota.CheckGPURequest(app.WorkspaceID, app.GPUCount*max(app.Replicas, 1), app.ID)
}

// validateReplicas guards more than one replica; stored is nil on create, and an app already replicated keeps the right to be edited.
func (s *Service) validateReplicas(app, stored *models.Application) error {
	if app.Replicas > MaxReplicas {
		return ErrTooManyReplicas
	}
	if !app.Replicated() {
		return nil
	}
	if stored == nil || stored.Replicas <= 1 {
		if err := s.quota.Require(app.WorkspaceID, quota.CapServiceRuntime); err != nil {
			return err
		}
	}
	if s.portBindings != nil && app.ID != 0 {
		if b, err := s.portBindings.ListApprovedByApp(app.ID); err == nil && len(b) > 0 {
			return ErrPortsReplicated
		}
	}
	return s.requireSharedStorage(app, app.Replicas)
}

func (s *Service) replicaSummary(app *models.Application, rel *models.Release) (running, desired uint64, restarts int, status string) {
	rows, err := s.replicas.ListByDeployment(rel.DeploymentID)
	if err != nil {
		return 0, uint64(max(app.Replicas, 1)), 0, "unknown"
	}
	want := max(app.Replicas, 1)
	if !rel.Active {
		want = app.CanaryReplicas()
	}
	worst := ""
	for i := range rows {
		r := &rows[i]
		if r.DesiredState != models.ReplicaDesiredRunning {
			continue
		}
		restarts += r.Restarts
		switch r.State {
		case models.ReplicaRunning:
			running++
		case models.ReplicaUnhealthy:
			worst = "unhealthy"
		}
	}
	switch {
	case app.Status.StopIntended():
		return running, 0, restarts, "stopped"
	case running >= uint64(want):
		status = "running"
	case running == 0 && worst != "":
		status = worst
	case running == 0 && len(rows) == 0:
		status = "no_container"
	default:
		status = "starting"
	}
	return running, uint64(want), restarts, status
}

func (s *Service) replicaLiveStatus(ctx context.Context, app *models.Application, rel *models.Release, ls LiveStatus, withStats bool) LiveStatus {
	running, desired, restarts, status := s.replicaSummary(app, rel)
	ls.Status, ls.RestartCount = status, restarts
	ls.ServiceReplicas, ls.ServiceRunningTasks = desired, running
	ls.Running = running > 0
	ls.HasContainer = status != "no_container"
	rep, err := s.pickReplica(app, 0)
	if err != nil {
		return ls
	}
	dc := s.replicaEngine(app, rep)
	if c, err := dc.InspectContainer(ctx, rep.ContainerID); err == nil {
		ls.ContainerState, ls.Health, ls.StartedAt, ls.Networks = c.State, c.Health, c.StartedAt, c.Networks
		if t, perr := time.Parse(time.RFC3339Nano, c.StartedAt); perr == nil {
			ls.UptimeSeconds = int64(time.Since(t).Seconds())
		}
		if withStats {
			if st, serr := docker.TotalStats(ctx, s.servingTargets(app), docker.ReadStatsOnce); serr == nil {
				ls.Stats = &st
			}
		}
	}
	return ls
}

func (s *Service) servingTargets(app *models.Application) []docker.StatsTarget {
	rows, err := s.replicas.ListByApp(app.ID)
	if err != nil {
		return nil
	}
	var out []docker.StatsTarget
	for i := range rows {
		if rows[i].Serving() && rows[i].ContainerID != "" {
			out = append(out, docker.StatsTarget{Client: s.replicaEngine(app, &rows[i]), ContainerID: rows[i].ContainerID})
		}
	}
	return out
}

func (s *Service) containerOf(ctx context.Context, app *models.Application, replica uint) (string, docker.Client, error) {
	if replica == 0 {
		return s.runtimeContainerID(ctx, app)
	}
	rep, err := s.pickReplica(app, replica)
	if err != nil {
		return "", nil, err
	}
	return rep.ContainerID, s.replicaEngine(app, rep), nil
}

func (s *Service) waitReplicas(ctx context.Context, app *models.Application) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		if rel := s.replicatedRelease(app); rel != nil {
			if running, desired, _, _ := s.replicaSummary(app, rel); running >= desired {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return errors.New("replicas did not become ready within 30s")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (s *Service) annotateContainerReplicas(app *models.Application) {
	rel := s.replicatedRelease(app)
	if rel == nil {
		return
	}
	rows, err := s.Replicas(app)
	if err != nil {
		return
	}
	running, desired, _, _ := s.replicaSummary(app, rel)
	app.RunningReplicas, app.DesiredReplicas = &running, &desired
	at := map[string]int{}
	for i := range rows {
		if !rows[i].Serving() || rows[i].NodeName == "" {
			continue
		}
		if _, ok := at[rows[i].NodeName]; !ok {
			at[rows[i].NodeName] = len(app.Nodes)
			app.Nodes = append(app.Nodes, models.NodePlacement{Name: rows[i].NodeName})
		}
		app.Nodes[at[rows[i].NodeName]].Tasks++
	}
}
