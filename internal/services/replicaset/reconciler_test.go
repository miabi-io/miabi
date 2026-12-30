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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/node"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

type serverRow struct {
	ID          uint `gorm:"primaryKey"`
	Name        string
	DisplayName string
	ClusterID   uint
	IsLocal     bool
	Cordoned    bool
	Schedulable bool
	Draining    bool
	SwarmNodeID string
	CPUCores    int
	MemoryBytes int64
	Labels      map[string]string `gorm:"serializer:json"`
}

func (serverRow) TableName() string { return "servers" }

type nodeFake struct {
	docker.Client
	down       bool
	next       int
	containers map[string]docker.Container
	starts     []string
}

var errDown = errors.New("connection refused")

func (n *nodeFake) InspectContainer(_ context.Context, id string) (docker.Container, error) {
	c, ok := n.containers[id]
	if !ok {
		return docker.Container{}, docker.ErrNotFound
	}
	return c, nil
}

func (n *nodeFake) set(id, state string) {
	c := n.containers[id]
	c.State = state
	n.containers[id] = c
}

func (n *nodeFake) StartContainer(_ context.Context, id string) error {
	n.starts = append(n.starts, id)
	n.set(id, "running")
	return nil
}

func (n *nodeFake) RestartContainer(ctx context.Context, id string, _ int) error {
	return n.StartContainer(ctx, id)
}

func (n *nodeFake) StopContainer(_ context.Context, id string, _ int) error {
	if _, ok := n.containers[id]; !ok {
		return docker.ErrNotFound
	}
	n.set(id, "exited")
	return nil
}

func (n *nodeFake) RemoveContainer(_ context.Context, id string, _ bool) error {
	delete(n.containers, id)
	return nil
}

func (n *nodeFake) ListContainers(context.Context, bool) ([]docker.Container, error) {
	var out []docker.Container
	for _, c := range n.containers {
		out = append(out, c)
	}
	return out, nil
}

func (n *nodeFake) ImageExists(context.Context, string) (bool, error) { return true, nil }

type world struct {
	t     *testing.T
	db    *gorm.DB
	r     *Reconciler
	reps  *repositories.AppReplicaRepository
	nodes map[uint]*nodeFake
	app   *models.Application
	now   time.Time

	startErr error
	busy     bool
	syncs    int
	events   []models.AppEventType
	log      []string
}

func (w *world) For(id uint) (docker.Client, error) {
	n := w.nodes[id]
	if n == nil || n.down {
		return nil, errDown
	}
	return n, nil
}

func (w *world) Pick(_ context.Context, app *models.Application, _ string, avoid ...uint) (uint, error) {
	rows, _ := w.reps.ListByApp(app.ID)
	load := map[uint]int{}
	for _, r := range rows {
		if r.ServerID != nil && r.DesiredState == models.ReplicaDesiredRunning {
			load[*r.ServerID]++
		}
	}
	best := uint(0)
	for _, id := range []uint{1, 2, 3} {
		var s serverRow
		if w.nodes[id] == nil || w.nodes[id].down || slices.Contains(avoid, id) || w.db.First(&s, id).Error != nil || s.Draining {
			continue
		}
		if best == 0 || load[id] < load[best] {
			best = id
		}
	}
	if best == 0 {
		return 0, errors.New("no node fits")
	}
	return best, nil
}

func (w *world) StartReplica(ctx context.Context, app *models.Application, _ *models.Release, rep *models.AppReplica, avoid ...uint) error {
	if w.startErr != nil {
		rep.State, rep.Message = models.ReplicaFailed, w.startErr.Error()
		_ = w.reps.Set(rep.ID, map[string]any{"state": rep.State, "message": rep.Message})
		return w.startErr
	}
	id, err := w.Pick(ctx, app, "", avoid...)
	if err != nil {
		return err
	}
	n := w.nodes[id]
	n.next++
	cid := fmt.Sprintf("n%d-c%d", id, n.next)
	alias := fmt.Sprintf("%s-r%d", node.AppAlias(app), rep.ID)
	n.containers[cid] = docker.Container{ID: cid, State: "running", Names: []string{"/" + alias},
		Labels: map[string]string{docker.LabelReplica: rep.UID, docker.LabelApp: fmt.Sprint(app.ID)}}
	rep.ServerID, rep.ContainerID, rep.Alias, rep.State = &id, cid, alias, models.ReplicaRunning
	w.log = append(w.log, fmt.Sprintf("start slot %d on %d", rep.Slot, id))
	return w.reps.Set(rep.ID, map[string]any{"server_id": id, "container_id": cid, "alias": alias, "state": rep.State, "message": "", "unreachable_since": nil})
}

func (w *world) RetireReplicas(_ *models.Application, reps []models.AppReplica) {
	for _, r := range reps {
		if r.ServerID != nil && r.ContainerID != "" {
			n := w.nodes[*r.ServerID]
			if n.down {
				_ = w.reps.Set(r.ID, map[string]any{"desired_state": models.ReplicaDesiredShutdown})
				continue
			}
			delete(n.containers, r.ContainerID)
		}
		w.log = append(w.log, fmt.Sprintf("retire slot %d", r.Slot))
		_ = w.reps.Delete(r.ID)
	}
}

func (w *world) Acquire(context.Context, uint) (bool, func(), error) { return !w.busy, func() {}, nil }

func (w *world) SyncRoute(context.Context, uint) error { w.syncs++; return nil }

func (w *world) Record(ev *models.AppEvent) { w.events = append(w.events, ev.Type) }

func dropUIDDefault(s *schema.Schema, seen map[*schema.Schema]bool) {
	if s == nil || seen[s] {
		return
	}
	seen[s] = true
	if f := s.LookUpField("uid"); f != nil {
		f.HasDefaultValue, f.DefaultValue, f.DefaultValueInterface = false, "", nil
	}
	for _, rel := range s.Relationships.Relations {
		dropUIDDefault(rel.FieldSchema, seen)
		if rel.JoinTable != nil {
			dropUIDDefault(rel.JoinTable, seen)
		}
	}
}

func openDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	tables := []any{&models.Application{}, &models.AppEnvVar{}, &models.Network{}, &models.AppPort{}, &models.Stack{},
		&models.Deployment{}, &models.Release{}, &models.AppReplica{}, &models.Volume{}}
	seen := map[*schema.Schema]bool{}
	for _, m := range tables {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(m); err != nil {
			t.Fatal(err)
		}
		dropUIDDefault(stmt.Schema, seen)
	}
	if err := db.AutoMigrate(append(tables, &serverRow{})...); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE UNIQUE INDEX one_live ON app_replicas (deployment_id, slot) WHERE desired_state = 'running'").Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func newWorld(t *testing.T, replicas int) *world {
	t.Helper()
	db := openDB(t)
	w := &world{t: t, db: db, reps: repositories.NewAppReplicaRepository(db), nodes: map[uint]*nodeFake{}, now: time.Now()}
	for _, id := range []uint{1, 2, 3} {
		w.nodes[id] = &nodeFake{containers: map[string]docker.Container{}}
		w.must(db.Create(&serverRow{ID: id, Name: fmt.Sprintf("n%d", id), ClusterID: 1, Schedulable: true}).Error)
	}
	w.app = &models.Application{Name: "web", Alias: "mb-app-x-1", Image: "nginx", Replicas: replicas, ClusterID: 1,
		RuntimeKind: models.RuntimeContainer, Status: models.AppStatusRunning}
	w.must(db.Create(w.app).Error)
	w.release(1, true)
	w.r = NewReconciler(Config{Apps: repositories.NewApplicationRepository(db), Releases: repositories.NewReleaseRepository(db),
		Replicas: w.reps, Servers: repositories.NewServerRepository(db), Clients: w, Picker: w, Runtime: w, Lock: w, Routes: w, Events: w,
		LostAfter: 2 * time.Minute})
	w.r.now = func() time.Time { return w.now }
	return w
}

func (w *world) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) release(version int, active bool) *models.Release {
	w.t.Helper()
	dep := &models.Deployment{ApplicationID: w.app.ID, Number: version}
	w.must(w.db.Create(dep).Error)
	rel := &models.Release{ApplicationID: w.app.ID, DeploymentID: dep.ID, Version: version, Image: "nginx", Active: active,
		Replicated: true, RuntimeKind: models.RuntimeContainer}
	w.must(w.db.Create(rel).Error)
	return rel
}

func (w *world) pass() []models.AppReplica {
	w.t.Helper()
	w.r.Reconcile(context.Background(), w.app.ID)
	return w.rows()
}

func (w *world) rows() []models.AppReplica {
	w.t.Helper()
	rows, err := w.reps.ListByApp(w.app.ID)
	w.must(err)
	return rows
}

func (w *world) scale(n int) { w.must(w.db.Model(w.app).Update("replicas", n).Error) }

func spread(rows []models.AppReplica) map[uint]int {
	out := map[uint]int{}
	for _, r := range rows {
		if r.Serving() {
			out[*r.ServerID]++
		}
	}
	return out
}

func containers(w *world) int {
	n := 0
	for _, f := range w.nodes {
		n += len(f.containers)
	}
	return n
}

func TestReconcileFollowsTheReplicaCount(t *testing.T) {
	w := newWorld(t, 3)
	if got := spread(w.pass()); got[1] != 1 || got[2] != 1 || got[3] != 1 {
		t.Fatalf("spread = %v, want one on each node", got)
	}
	w.log = nil
	if w.pass(); len(w.log) != 0 {
		t.Fatalf("a settled app was touched: %v", w.log)
	}
	w.scale(5)
	if got := w.pass(); len(got) != 5 || containers(w) != 5 {
		t.Fatalf("scaled up to %d rows and %d containers, want 5", len(got), containers(w))
	}
	w.scale(1)
	if got := w.pass(); len(got) != 1 || got[0].Slot != 0 || containers(w) != 1 {
		t.Fatalf("scaled down to %+v with %d containers, want slot 0 alone", got, containers(w))
	}
}

func TestReconcileLeavesAnAppBeingDeployedAlone(t *testing.T) {
	w := newWorld(t, 2)
	w.busy = true
	if got := w.pass(); len(got) != 0 {
		t.Fatalf("started %d replicas during a deploy", len(got))
	}
}

func TestDeadReplicaRestartsWithBackoffThenMoves(t *testing.T) {
	w := newWorld(t, 1)
	rep := w.pass()[0]
	n := w.nodes[*rep.ServerID]
	for want := 1; want <= moveAfter; want++ {
		n.set(rep.ContainerID, "exited")
		w.pass()
		if len(n.starts) != want {
			t.Fatalf("restarts = %d, want %d", len(n.starts), want)
		}
		n.set(rep.ContainerID, "exited")
		if w.pass(); len(n.starts) != want {
			t.Fatal("restarted again before the backoff ended")
		}
		w.now = w.now.Add(maxBackoff)
	}
	got := w.pass()[0]
	if *got.ServerID == *rep.ServerID || got.ContainerID == rep.ContainerID || got.ID != rep.ID {
		t.Fatalf("replica = %+v, want it started again on another node", got)
	}
	if containers(w) != 1 {
		t.Fatalf("%d containers left, want 1", containers(w))
	}
}

func TestStableReplicaForgetsItsFailures(t *testing.T) {
	w := newWorld(t, 1)
	rep := w.pass()[0]
	n := w.nodes[*rep.ServerID]
	n.set(rep.ContainerID, "exited")
	w.pass()
	c := n.containers[rep.ContainerID]
	c.StartedAt = w.now.Format(time.RFC3339Nano)
	n.containers[rep.ContainerID] = c
	w.now = w.now.Add(stableAfter + time.Minute)
	if got := w.pass()[0]; got.Failures != 0 || got.Restarts != 1 || got.NextAttemptAt != nil {
		t.Fatalf("failures = %d, restarts = %d, want 0 and 1", got.Failures, got.Restarts)
	}
}

func TestRemovedContainerIsReplaced(t *testing.T) {
	w := newWorld(t, 2)
	rep := w.pass()[0]
	delete(w.nodes[*rep.ServerID].containers, rep.ContainerID)
	if got := w.pass(); len(got) != 2 || containers(w) != 2 || !got[0].Serving() {
		t.Fatalf("rows = %+v with %d containers, want both running", got, containers(w))
	}
}

func TestLostNodeIsReplacedOnlyAfterTheGracePeriod(t *testing.T) {
	w := newWorld(t, 3)
	w.pass()
	w.nodes[3].down = true
	w.pass()
	w.now = w.now.Add(time.Minute)
	w.log = nil
	if w.pass(); len(w.log) != 0 {
		t.Fatalf("moved inside the grace period: %v", w.log)
	}
	w.now = w.now.Add(2 * time.Minute)
	got := spread(w.pass())
	if got[1]+got[2] != 3 || got[3] != 0 {
		t.Fatalf("spread = %v, want all three on the nodes that are up", got)
	}
	if !slices.Contains(w.events, models.EventReplicaRescheduled) {
		t.Fatalf("events = %v, want a reschedule", w.events)
	}
	w.nodes[3].down = false
	w.now = w.now.Add(time.Minute)
	if rows := w.pass(); len(rows) != 3 || len(w.nodes[3].containers) != 0 {
		t.Fatalf("%d rows and %d stale containers after the node returned, want 3 and 0", len(rows), len(w.nodes[3].containers))
	}
}

func TestShortOutageChangesNothing(t *testing.T) {
	w := newWorld(t, 3)
	w.pass()
	w.nodes[2].down = true
	w.pass()
	w.nodes[2].down = false
	w.now = w.now.Add(time.Minute)
	w.log = nil
	for _, r := range w.pass() {
		if r.UnreachableSince != nil {
			t.Errorf("replica %d still counts as unreachable", r.ID)
		}
	}
	if len(w.log) != 0 {
		t.Fatalf("a short outage moved replicas: %v", w.log)
	}
}

func TestLostReplicaStaysWhenNoOtherNodeFits(t *testing.T) {
	w := newWorld(t, 1)
	w.pass()
	for _, n := range w.nodes {
		n.down = true
	}
	w.pass()
	w.now = w.now.Add(5 * time.Minute)
	got := w.pass()
	if len(got) != 1 || got[0].State != models.ReplicaUnhealthy || got[0].DesiredState != models.ReplicaDesiredRunning ||
		!strings.Contains(got[0].Message, "no node fits") {
		t.Fatalf("replica = %+v, want it kept as unhealthy with the reason", got[0])
	}
}

func TestMassLossIsRateLimited(t *testing.T) {
	w := newWorld(t, 36)
	w.pass()
	w.nodes[3].down = true
	w.pass()
	w.now = w.now.Add(3 * time.Minute)
	w.log = nil
	w.pass()
	if len(w.log) != movesPerMinute {
		t.Fatalf("moved %d replicas in one pass, want %d", len(w.log), movesPerMinute)
	}
	w.now = w.now.Add(61 * time.Second)
	w.pass()
	if got := spread(w.rows()); got[1]+got[2] != 36 {
		t.Fatalf("spread = %v, want the rest moved a minute later", got)
	}
}

func TestDrainStartsTheReplacementFirst(t *testing.T) {
	w := newWorld(t, 3)
	w.pass()
	w.must(w.db.Table("servers").Where("id = 2").Update("draining", true).Error)
	w.log = nil
	got := spread(w.pass())
	if got[2] != 0 || got[1]+got[3] != 3 {
		t.Fatalf("spread = %v, want node 2 empty", got)
	}
	if len(w.log) != 2 || !strings.HasPrefix(w.log[0], "start") || !strings.HasPrefix(w.log[1], "retire") {
		t.Fatalf("log = %v, want the start before the retire", w.log)
	}
	slots := map[int]bool{}
	for _, r := range w.rows() {
		slots[r.Slot] = true
	}
	if !slots[0] || !slots[1] || !slots[2] {
		t.Fatalf("slots = %v, want 0, 1 and 2", slots)
	}
}

func TestDrainKeepsAReplicaWithNowhereToGo(t *testing.T) {
	w := newWorld(t, 1)
	w.pass()
	w.must(w.db.Exec("UPDATE servers SET draining = 1").Error)
	got := w.pass()
	if len(got) != 1 || !got[0].Serving() || !strings.Contains(got[0].Message, "draining") {
		t.Fatalf("replica = %+v, want it still serving with a reason", got[0])
	}
}

func TestStoppedAppStaysStopped(t *testing.T) {
	w := newWorld(t, 2)
	w.pass()
	w.must(w.db.Model(w.app).Update("status", models.AppStatusStopped).Error)
	w.log = nil
	for _, r := range w.pass() {
		if r.State != models.ReplicaStopped {
			t.Errorf("replica %d is %s, want stopped", r.ID, r.State)
		}
	}
	if w.pass(); len(w.log) != 0 {
		t.Fatalf("a stopped app was touched: %v", w.log)
	}
}

// The app already says "service" while the switch deploys, but its containers still serve every request.
func TestReplicasSurviveUntilTheServiceIsReleased(t *testing.T) {
	w := newWorld(t, 2)
	w.pass()
	w.must(w.db.Model(w.app).Update("runtime_kind", models.RuntimeService).Error)
	if got := w.pass(); len(got) != 2 || containers(w) != 2 {
		t.Fatalf("%d rows and %d containers before the service is released, want 2", len(got), containers(w))
	}
	w.must(w.db.Exec("UPDATE releases SET active = 0").Error)
	w.must(w.db.Create(&models.Release{ApplicationID: w.app.ID, DeploymentID: 99, Version: 2, Image: "nginx", Active: true,
		RuntimeKind: models.RuntimeService}).Error)
	if w.pass(); containers(w) != 0 {
		t.Fatalf("%d containers left once the service serves", containers(w))
	}
}

func TestReplicasOfAReplacedReleaseAreRetired(t *testing.T) {
	w := newWorld(t, 2)
	w.pass()
	w.must(w.db.Exec("UPDATE releases SET active = 0").Error)
	next := w.release(2, true)
	for _, r := range w.pass() {
		if r.DeploymentID != next.DeploymentID {
			t.Errorf("replica %d still belongs to the old release", r.ID)
		}
	}
	if containers(w) != 2 {
		t.Fatalf("%d containers, want the new release's 2", containers(w))
	}
}

func TestCanaryReplicasFollowTheWeight(t *testing.T) {
	w := newWorld(t, 4)
	canary := w.release(2, false)
	w.must(w.db.Model(w.app).Updates(map[string]any{"canary_release_id": canary.ID, "canary_weight": 10}).Error)
	count := func() (n int) {
		for _, r := range w.pass() {
			if r.Canary && r.DeploymentID == canary.DeploymentID {
				n++
			}
		}
		return n
	}
	if n := count(); n != 1 {
		t.Fatalf("%d canary replicas at 10%%, want 1", n)
	}
	w.must(w.db.Model(w.app).Update("canary_weight", 50).Error)
	if n := count(); n != 2 {
		t.Fatalf("%d canary replicas at 50%%, want 2", n)
	}
}

func TestFailedStartBacksOffAndReportsOnce(t *testing.T) {
	w := newWorld(t, 1)
	w.startErr = errors.New("pull image: denied")
	w.pass()
	w.pass()
	rep := w.rows()[0]
	if rep.Failures != 1 || rep.NextAttemptAt == nil {
		t.Fatalf("failures = %d, want one attempt before the backoff ends", rep.Failures)
	}
	w.now = w.now.Add(maxBackoff)
	w.pass()
	if len(w.events) != 1 || w.events[0] != models.EventReplicaFailed {
		t.Fatalf("events = %v, want one for the same reason", w.events)
	}
}

func TestOrphansAreRemovedOnlyWhenOurs(t *testing.T) {
	w := newWorld(t, 1)
	w.pass()
	label := func(uid string) map[string]string {
		return map[string]string{docker.LabelReplica: uid, docker.LabelApp: fmt.Sprint(w.app.ID)}
	}
	alias := node.AppAlias(w.app)
	w.nodes[2].containers = map[string]docker.Container{
		"orphan":  {ID: "orphan", Names: []string{"/" + alias + "-r99"}, Labels: label("gone")},
		"foreign": {ID: "foreign", Names: []string{"/mb-app-other-1-r99"}, Labels: label("theirs")},
		"plain":   {ID: "plain", Names: []string{"/" + alias}},
	}
	w.r.removeOrphans(context.Background())
	if _, ok := w.nodes[2].containers["orphan"]; ok || len(w.nodes[2].containers) != 2 {
		t.Fatalf("containers = %v, want only the orphan removed", w.nodes[2].containers)
	}
	if len(w.nodes[1].containers) != 1 {
		t.Fatal("a tracked replica was removed")
	}
}

func TestBackoffGrowsToItsCap(t *testing.T) {
	if got := []time.Duration{backoffFor(1), backoffFor(2), backoffFor(3), backoffFor(50)}; !slices.Equal(got,
		[]time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second, maxBackoff}) {
		t.Errorf("backoff = %v", got)
	}
}

func TestRunStopsWithItsContext(t *testing.T) {
	w := newWorld(t, 2)
	w.pass()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.r.Run(ctx); close(done) }()
	w.r.Kick(w.app.ID)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop with its context")
	}
}

type clusterFake struct{ swarm bool }

func (c clusterFake) IsSwarm(uint) bool { return c.swarm }
func (clusterFake) Manager(context.Context, uint) (docker.Client, error) {
	return nil, errDown
}

func TestPlannerCandidates(t *testing.T) {
	for _, tc := range []struct {
		name  string
		swarm bool
		avoid []uint
		want  uint
	}{
		{"swarm spreads to the emptiest node", true, nil, 3},
		{"avoids a node while another fits", true, []uint{3}, 2},
		{"takes an avoided node over none", false, []uint{1}, 1},
		{"without an overlay only the app's node", false, nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, 2)
			w.app.ServerID = 1
			w.must(w.db.Exec("CREATE TABLE database_instances (server_id INTEGER, nano_cpus INTEGER, memory_bytes INTEGER)").Error)
			w.must(w.db.Exec("UPDATE servers SET cpu_cores = 4, memory_bytes = 8000000000").Error)
			for i, srv := range []uint{1, 1, 2} {
				w.must(w.reps.Create(&models.AppReplica{ApplicationID: w.app.ID, DeploymentID: 1, Slot: i, ServerID: &srv,
					DesiredState: models.ReplicaDesiredRunning, State: models.ReplicaRunning}))
			}
			p := &Planner{Servers: repositories.NewServerRepository(w.db), Replicas: w.reps, Clients: w, Cluster: clusterFake{tc.swarm}}
			got, err := p.Pick(context.Background(), w.app, "nginx", tc.avoid...)
			if err != nil || got != tc.want {
				t.Fatalf("Pick = %d, %v, want %d", got, err, tc.want)
			}
		})
	}
}

func TestPlannerSpreadsAReleaseByItsOwnReplicas(t *testing.T) {
	w := newWorld(t, 3)
	w.must(w.db.Exec("CREATE TABLE database_instances (server_id INTEGER, nano_cpus INTEGER, memory_bytes INTEGER)").Error)
	w.must(w.db.Exec("UPDATE servers SET cpu_cores = 4, memory_bytes = 8000000000").Error)
	// The old release is on nodes 2 and 3, the new one already has a replica on node 1.
	for i, at := range []struct{ deployment, server uint }{{1, 2}, {1, 2}, {1, 3}, {1, 3}, {2, 1}} {
		w.must(w.reps.Create(&models.AppReplica{ApplicationID: w.app.ID, DeploymentID: at.deployment, Slot: i, ServerID: &at.server,
			DesiredState: models.ReplicaDesiredRunning, State: models.ReplicaRunning}))
	}
	p := &Planner{Servers: repositories.NewServerRepository(w.db), Replicas: w.reps, Clients: w, Cluster: clusterFake{true}}
	w.app.ReplicaDeploymentID = 2
	if got, err := p.Pick(context.Background(), w.app, "nginx"); err != nil || got == 1 {
		t.Fatalf("Pick = %d, %v, want a node without the new release", got, err)
	}
}

func TestPlannerRefusesWhileTheSwarmManagerIsDown(t *testing.T) {
	w := newWorld(t, 2)
	w.app.ServerID = 1
	w.must(w.db.Exec("CREATE TABLE database_instances (server_id INTEGER, nano_cpus INTEGER, memory_bytes INTEGER)").Error)
	w.must(w.db.Exec("CREATE TABLE clusters (id INTEGER PRIMARY KEY, mode TEXT, is_default BOOLEAN, deleted_at DATETIME)").Error)
	w.must(w.db.Exec("INSERT INTO clusters (id, mode, is_default) VALUES (?, 'swarm', true)", w.app.ClusterID).Error)
	p := &Planner{Servers: repositories.NewServerRepository(w.db), Replicas: w.reps, Clusters: repositories.NewClusterRepository(w.db),
		Clients: w, Cluster: clusterFake{false}}
	if got, err := p.Pick(context.Background(), w.app, "nginx"); !errors.Is(err, ErrManagerDown) {
		t.Fatalf("Pick = %d, %v, want ErrManagerDown", got, err)
	}
	w.must(w.db.Exec("UPDATE clusters SET mode = 'standalone'").Error)
	if got, err := p.Pick(context.Background(), w.app, "nginx"); err != nil || got != 1 {
		t.Fatalf("Pick on a single-node location = %d, %v, want 1", got, err)
	}
}
