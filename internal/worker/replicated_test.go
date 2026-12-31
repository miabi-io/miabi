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

package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hibiken/asynq"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/analytics"
	"github.com/miabi-io/miabi/internal/services/node"
	"github.com/miabi-io/miabi/internal/services/replicaset"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// fleet is three nodes that share one step log, so the order across nodes can be asserted.
type fleet struct {
	steps []string
	specs []docker.RunSpec
	// failFrom makes every container from this one on exit at once; 0 never fails.
	failFrom int
	picks    int
	runs     int
	onPick   func()
	pickErr  error
}

type fleetNode struct {
	specFake
	f  *fleet
	id uint
}

func (n *fleetNode) Engine(context.Context) (string, error) { return docker.EngineDocker, nil }

func (n *fleetNode) step(format string, a ...any) {
	n.f.steps = append(n.f.steps, fmt.Sprintf("n%d ", n.id)+fmt.Sprintf(format, a...))
}

func (n *fleetNode) PullImage(context.Context, string, *docker.RegistryAuth) error { return nil }

func (n *fleetNode) RunContainer(_ context.Context, spec docker.RunSpec) (string, error) {
	n.f.runs++
	n.f.specs = append(n.f.specs, spec)
	id := fmt.Sprintf("c%d", n.f.runs)
	n.step("run %s", id)
	if n.f.failFrom > 0 && n.f.runs >= n.f.failFrom {
		return "", errors.New("exec format error")
	}
	return id, nil
}

func (n *fleetNode) StopContainer(_ context.Context, id string, _ int) error {
	n.step("stop %s", id)
	return nil
}

func (n *fleetNode) RemoveContainer(context.Context, string, bool) error { return nil }

type fleetClients map[uint]*fleetNode

func (c fleetClients) For(id uint) (docker.Client, error) { return c[id], nil }
func (fleetClients) LocalID() uint                        { return 1 }

func (f *fleet) Pick(context.Context, *models.Application, string, ...uint) (uint, error) {
	f.picks++
	if f.onPick != nil {
		f.onPick()
	}
	if f.pickErr != nil {
		return 0, f.pickErr
	}
	return uint((f.picks-1)%3) + 1, nil
}

func newFleet(t *testing.T, strategy models.DeployStrategy, replicas int) (*specHarness, *fleet) {
	t.Helper()
	s := newSpecHarness(t, strategy)
	stmt := &gorm.Statement{DB: s.db}
	if err := stmt.Parse(&models.AppReplica{}); err != nil {
		t.Fatal(err)
	}
	dropUIDDefault(stmt.Schema, map[*schema.Schema]bool{})
	if err := s.db.AutoMigrate(&models.AppReplica{}); err != nil {
		t.Fatal(err)
	}
	f := &fleet{}
	clients := fleetClients{}
	for _, id := range []uint{1, 2, 3} {
		clients[id] = &fleetNode{f: f, id: id, specFake: specFake{state: docker.Container{State: "running", Health: "healthy"}, arch: "amd64"}}
	}
	s.h.clients = clients
	s.h.SetReplicas(repositories.NewAppReplicaRepository(s.db), f)
	s.app.Replicas, s.app.ServerID = replicas, 1
	if err := s.db.Model(&models.Application{}).Where("id = ?", s.app.ID).Updates(map[string]any{"replicas": replicas, "server_id": 1}).Error; err != nil {
		t.Fatal(err)
	}
	return s, f
}

func (s *specHarness) next(t *testing.T, strategy models.DeployStrategy) *models.Deployment {
	t.Helper()
	dep := &models.Deployment{ApplicationID: s.app.ID, Image: "nginx:3", Strategy: strategy}
	if err := s.db.Create(dep).Error; err != nil {
		t.Fatal(err)
	}
	return dep
}

func (s *specHarness) deploy(t *testing.T, dep *models.Deployment) []models.AppReplica {
	t.Helper()
	s.h.run(context.Background(), s.app, dep)
	rows, err := s.h.replicas.ListByDeployment(dep.ID)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestReplicatedDeployReplacesASingleContainerOnItsOwnNode(t *testing.T) {
	s, f := newFleet(t, models.DeployRolling, 3)
	// The deploy itself may work from another node than the one the old container is on.
	s.app.ServerID = 2
	rows := s.deploy(t, s.dep)
	if len(rows) != 3 {
		t.Fatalf("%d replicas (error %q), want 3", len(rows), s.dep.Error)
	}
	names := map[string]bool{}
	for i, r := range rows {
		if !r.Serving() || *r.ServerID != uint(i+1) {
			t.Errorf("replica %d = %+v, want it running on node %d", i, r, i+1)
		}
		names[f.specs[i].Name] = true
		if f.specs[i].Name != r.Alias || f.specs[i].Labels[docker.LabelReplica] != r.UID {
			t.Errorf("container %q does not carry its replica's alias and uid", f.specs[i].Name)
		}
	}
	if len(names) != 3 {
		t.Errorf("names = %v, want them unique", names)
	}
	rel, err := s.h.releases.FindActive(s.app.ID)
	if err != nil || !rel.Replicated || rel.ContainerID != "" || rel.DeploymentID != s.dep.ID {
		t.Fatalf("active release = %+v, %v", rel, err)
	}
	if last := f.steps[len(f.steps)-1]; last != "n1 stop old" {
		t.Errorf("last step = %q, want the old container stopped on node 1", last)
	}
}

func TestRollingReplacesOneReplicaAtATime(t *testing.T) {
	s, f := newFleet(t, models.DeployRolling, 3)
	s.deploy(t, s.dep)
	f.steps = nil
	s.deploy(t, s.next(t, models.DeployRolling))
	want := []string{"n1 run c4", "n1 stop c1", "n2 run c5", "n2 stop c2", "n3 run c6", "n3 stop c3"}
	if !slices.Equal(f.steps, want) {
		t.Fatalf("steps = %v, want %v", f.steps, want)
	}
}

func TestRollingLogsTheDrainOfEachOldReplica(t *testing.T) {
	s, _ := newFleet(t, models.DeployRolling, 2)
	s.deploy(t, s.dep)
	dep := s.next(t, models.DeployRolling)
	s.deploy(t, dep)
	logs := depState(t, s.h, dep.ID).Logs
	at := 0
	for _, want := range []string{
		"replica 1 of 2 is running", "draining 1 replica(s) of previous release v2", "retired 1 of 2 replica(s)",
		"replica 2 of 2 is running", "draining 1 replica(s) of previous release v2", "retired 2 of 2 replica(s)", "deployment succeeded",
	} {
		i := strings.Index(logs[at:], want)
		if i < 0 {
			t.Fatalf("%q is missing or out of order in:\n%s", want, logs)
		}
		at += i + len(want)
	}
	if first := depState(t, s.h, s.dep.ID).Logs; strings.Contains(first, "retired") {
		t.Errorf("a first deploy retired something:\n%s", first)
	}
}

func TestRollingHonorsParallelismAndRetiresAScaleDown(t *testing.T) {
	s, f := newFleet(t, models.DeployRolling, 5)
	s.deploy(t, s.dep)
	f.steps = nil
	s.app.Replicas = 2
	s.app.UpdateConfig = &models.ServiceUpdateConfig{Parallelism: 2}
	if rows := s.deploy(t, s.next(t, models.DeployRolling)); len(rows) != 2 {
		t.Fatalf("%d replicas, want 2", len(rows))
	}
	kinds := ""
	for _, st := range f.steps {
		kinds += strings.Fields(st)[1][:1]
	}
	if kinds != "rrsssss" {
		t.Fatalf("steps = %v, want two starts, then all five old ones stopped", f.steps)
	}
}

func TestFailedRolloutStopsAndKeepsTheOldRelease(t *testing.T) {
	s, f := newFleet(t, models.DeployRolling, 3)
	s.deploy(t, s.dep)
	f.failFrom = 5
	dep := s.next(t, models.DeployRolling)
	if rows := s.deploy(t, dep); len(rows) != 0 {
		t.Fatalf("%d new replicas left behind", len(rows))
	}
	if dep.Status != models.DeploymentFailed || !strings.Contains(dep.Error, "replica 2 of 3") {
		t.Fatalf("deployment = %s %q, want it failed naming the replica", dep.Status, dep.Error)
	}
	if f.runs != 5 {
		t.Errorf("%d containers were tried, want it to stop at the first failure", f.runs)
	}
	rel, err := s.h.releases.FindActive(s.app.ID)
	if err != nil || rel.DeploymentID != s.dep.ID {
		t.Fatalf("active release = %+v, %v, want the old one", rel, err)
	}
	old, _ := s.h.replicas.ListByDeployment(s.dep.ID)
	if len(old) != 2 {
		t.Errorf("%d old replicas left, want the 2 that were not replaced yet", len(old))
	}
	if app, _ := s.h.apps.FindByID(s.app.ID); app.Status == models.AppStatusFailed {
		t.Error("the app is marked failed while its old release serves")
	}
}

func TestRecreateStopsEverythingFirst(t *testing.T) {
	s, f := newFleet(t, models.DeployRolling, 2)
	s.deploy(t, s.dep)
	f.steps = nil
	s.deploy(t, s.next(t, models.DeployRecreate))
	if len(f.steps) != 4 || !strings.Contains(f.steps[1], "stop") || !strings.Contains(f.steps[2], "run") {
		t.Fatalf("steps = %v, want both stops before both starts", f.steps)
	}
}

// Other apps use the hostname, but a canary answering it would take their traffic.
func TestStableReplicasShareTheAppHostname(t *testing.T) {
	s, f := newFleet(t, models.DeployRolling, 2)
	host := node.AppAlias(s.app)
	s.app.CanaryWeight = 10
	s.deploy(t, s.dep)
	s.deploy(t, s.next(t, models.DeployCanary))
	if len(f.specs) != 3 {
		t.Fatalf("%d containers, want 2 stable and a canary", len(f.specs))
	}
	for i, spec := range f.specs {
		if got, want := slices.Contains(spec.AliasesByNetwork["ws-net"], host), i < 2; got != want {
			t.Errorf("container %s answers %s = %v, want %v", spec.Name, host, got, want)
		}
		if slices.Contains(spec.NetworkAliases, host) {
			t.Errorf("container %s takes %s on the shared proxy network", spec.Name, host)
		}
	}
}

func TestCanaryAddsReplicasBesideTheStableOnes(t *testing.T) {
	s, _ := newFleet(t, models.DeployRolling, 4)
	s.app.CanaryWeight = 10
	s.deploy(t, s.dep)
	dep := s.next(t, models.DeployCanary)
	rows := s.deploy(t, dep)
	if len(rows) != 1 || !rows[0].Canary {
		t.Fatalf("canary replicas = %+v (error %q), want one", rows, dep.Error)
	}
	if v := analytics.VariantOf("http://" + rows[0].Alias + ":80"); v != analytics.VariantCanary {
		t.Errorf("traffic of %s counts as %s, so the canary guard would miss its errors", rows[0].Alias, v)
	}
	if stable, _ := s.h.replicas.ListByDeployment(s.dep.ID); len(stable) != 4 {
		t.Fatalf("%d stable replicas, want all 4 kept", len(stable))
	}
	app, _ := s.h.apps.FindByID(s.app.ID)
	if app.CanaryReleaseID == nil {
		t.Fatal("no canary release was recorded")
	}
}

func TestRetriedDeployDropsItsInterruptedReplicas(t *testing.T) {
	s, _ := newFleet(t, models.DeployRolling, 2)
	n := uint(3)
	stale := &models.AppReplica{ApplicationID: s.app.ID, DeploymentID: s.dep.ID, ServerID: &n, ContainerID: "stale",
		DesiredState: models.ReplicaDesiredRunning, State: models.ReplicaStarting}
	if err := s.h.replicas.Create(stale); err != nil {
		t.Fatal(err)
	}
	rows := s.deploy(t, s.dep)
	if len(rows) != 2 || rows[0].ID == stale.ID {
		t.Fatalf("replicas = %+v, want two fresh ones", rows)
	}
}

func TestReplicatedDeployRefusesPublishedPorts(t *testing.T) {
	s, f := newFleet(t, models.DeployRolling, 2)
	s.publish(t)
	if rows := s.deploy(t, s.dep); len(rows) != 0 || !strings.Contains(s.dep.Error, "host ports") {
		t.Fatalf("replicas = %d, error = %q, want a refusal naming host ports", len(rows), s.dep.Error)
	}
	if f.runs != 0 {
		t.Error("a container was started")
	}
}

func TestScalingBackToOneDeploysASingleContainer(t *testing.T) {
	s, f := newFleet(t, models.DeployRolling, 2)
	s.deploy(t, s.dep)
	s.app.Replicas = 1
	if err := s.h.apps.SetReplicas(s.app.ID, 1); err != nil {
		t.Fatal(err)
	}
	s.deploy(t, s.next(t, models.DeployRolling))
	rel, err := s.h.releases.FindActive(s.app.ID)
	if err != nil || rel.Replicated || rel.ContainerID == "" {
		t.Fatalf("active release = %+v, %v, want a plain container", rel, err)
	}
	if left, _ := s.h.replicas.ListByApp(s.app.ID); len(left) != 0 {
		t.Fatalf("%d replicas left; steps %v", len(left), f.steps)
	}
}

func TestReplacedReplicaDoesNotCountAgainstItsOldNode(t *testing.T) {
	s, f := newFleet(t, models.DeployRolling, 2)
	rep := s.deploy(t, s.dep)[1]
	rel, err := s.h.releases.FindActive(s.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.onPick = func() {
		if row, err := s.h.replicas.FindInApp(s.app.ID, rep.ID); err != nil || row.ServerID != nil {
			t.Errorf("replica = %+v, %v, want no node while it is placed again", row, err)
		}
	}
	if err := s.h.StartReplica(context.Background(), s.app, rel, &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.Serving() {
		t.Errorf("replica = %+v, want it running again", rep)
	}
}

func (s *specHarness) process(t *testing.T, dep *models.Deployment) *models.Deployment {
	t.Helper()
	body, err := json.Marshal(DeployPayload{DeploymentID: dep.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.h.ProcessTask(context.Background(), asynq.NewTask("deploy", body)); err != nil {
		t.Logf("ProcessTask: %v", err)
	}
	got, err := s.h.deployments.FindByID(dep.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestReplicatedDeployThatCannotBePlacedStopsNothing(t *testing.T) {
	for _, strategy := range []models.DeployStrategy{models.DeployRolling, models.DeployRecreate, models.DeployCanary} {
		t.Run(string(strategy), func(t *testing.T) {
			s, f := newFleet(t, models.DeployRolling, 2)
			s.deploy(t, s.dep)
			f.steps, f.pickErr = nil, replicaset.ErrManagerDown
			dep := s.process(t, s.next(t, strategy))
			if dep.Status != models.DeploymentFailed || dep.Error != replicaset.ErrManagerDown.Error() {
				t.Fatalf("deployment = %s %q, want it failed with the placement reason", dep.Status, dep.Error)
			}
			if len(f.steps) != 0 {
				t.Errorf("steps = %v, want no container touched", f.steps)
			}
			if app, _ := s.h.apps.FindByID(s.app.ID); app.Status == models.AppStatusFailed {
				t.Error("the app is marked failed while its old release serves")
			}
		})
	}
}

func TestRecreateMayFreeTheRoomItNeeds(t *testing.T) {
	s, f := newFleet(t, models.DeployRolling, 2)
	s.deploy(t, s.dep)
	picks := 0
	f.pickErr = &replicaset.UnschedulableError{}
	f.onPick = func() {
		if picks++; picks > 1 {
			f.pickErr = nil
		}
	}
	if dep := s.process(t, s.next(t, models.DeployRecreate)); dep.Status != models.DeploymentSucceeded {
		t.Fatalf("deployment = %s %q, want it to succeed once the old replicas are gone", dep.Status, dep.Error)
	}
}
