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
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/node"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// specFake records the specs a deploy creates and the order of its container calls.
type specFake struct {
	docker.Client
	steps  []string
	specs  []docker.RunSpec
	runErr error
	state  docker.Container
	arch   string
}

func (f *specFake) Engine(context.Context) (string, error) { return docker.EngineDocker, nil }

func (f *specFake) Info(context.Context) (docker.Info, error) { return docker.Info{Arch: f.arch}, nil }

func (f *specFake) ImageExists(context.Context, string) (bool, error) { return false, nil }

func (f *specFake) PullImage(_ context.Context, ref string, _ *docker.RegistryAuth) error {
	f.steps = append(f.steps, "pull "+ref)
	return nil
}

func (f *specFake) EnsureNetworkSpec(context.Context, docker.NetworkSpec) (string, error) {
	return "net", nil
}

func (f *specFake) ListNetworks(context.Context) ([]docker.Network, error) {
	return []docker.Network{{Name: "ws-net"}}, nil
}

func (f *specFake) RunOneShot(_ context.Context, spec docker.RunSpec) (int, string, error) {
	f.steps = append(f.steps, strings.Join(spec.Entrypoint, " "))
	return 0, "", nil
}

func (f *specFake) RunContainer(_ context.Context, spec docker.RunSpec) (string, error) {
	f.steps = append(f.steps, "run "+spec.Name)
	f.specs = append(f.specs, spec)
	return "new", f.runErr
}

func (f *specFake) InspectContainer(context.Context, string) (docker.Container, error) {
	return f.state, nil
}

func (f *specFake) StreamLogs(context.Context, string, bool, string, func(docker.LogLine) error) error {
	f.steps = append(f.steps, "logs")
	return nil
}

func (f *specFake) StopContainer(_ context.Context, id string, _ int) error {
	f.steps = append(f.steps, "stop "+id)
	return nil
}

func (f *specFake) RemoveContainer(_ context.Context, id string, _ bool) error {
	f.steps = append(f.steps, "remove "+id)
	return nil
}

type gpuFake struct {
	servers  []uint
	released int
}

func (g *gpuFake) Preflight(*models.Application) error { return nil }

func (g *gpuFake) ResolveDevices(_ context.Context, app *models.Application, _ docker.Client) ([]docker.GPURequest, func(), error) {
	g.servers = append(g.servers, app.ServerID)
	return []docker.GPURequest{{DeviceIDs: []string{"GPU-a"}, Capabilities: [][]string{{"gpu"}}}}, func() { g.released++ }, nil
}

type specHarness struct {
	h    *DeployHandler
	db   *gorm.DB
	fake *specFake
	app  *models.Application
	dep  *models.Deployment
}

func newSpecHarness(t *testing.T, strategy models.DeployStrategy) *specHarness {
	t.Helper()
	h, _, db := newSwapHarness(t)
	for _, m := range []any{&models.PortBinding{}, &models.Route{}, &models.Volume{}} {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(m); err != nil {
			t.Fatal(err)
		}
		dropUIDDefault(stmt.Schema, map[*schema.Schema]bool{})
		if err := db.AutoMigrate(m); err != nil {
			t.Fatal(err)
		}
	}
	fake := &specFake{state: docker.Container{State: "running", Health: "healthy"}, arch: "amd64"}
	h.clients = stopClients{fake}
	h.runtimeBuilder = &runtimeBuilder{}
	h.routes = nil
	h.volumes = repositories.NewVolumeRepository(db)
	h.portBindings = repositories.NewPortBindingRepository(db)

	app := &models.Application{
		WorkspaceID: 7, Name: "web", Alias: "mb-app-x-1", Image: "nginx", Tag: "1", Port: 80,
		SourceType: models.AppSourceImage, RuntimeKind: models.RuntimeContainer,
		RestartPolicy: "always", MiabiEnvDisabled: true,
	}
	if err := db.Create(app).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.Release{ApplicationID: app.ID, Version: 1, ContainerID: "old", Active: true}).Error; err != nil {
		t.Fatal(err)
	}
	dep := &models.Deployment{ApplicationID: app.ID, Image: "nginx:2", Strategy: strategy}
	if err := db.Create(dep).Error; err != nil {
		t.Fatal(err)
	}

	app.Command = []string{"serve"}
	app.Entrypoint = []string{"/entry"}
	app.ContainerLabels = map[string]string{"team": "core"}
	app.EnvVars = []models.AppEnvVar{{Key: "A", Value: "1"}}
	app.Networks = []models.Network{{DockerName: "ws-net"}}
	app.Mounts = []models.AppMount{
		{DockerName: "data", Path: "/data", ReadOnly: true},
		{HostPath: "/srv/files", Path: "/files", ReadOnly: true},
	}
	app.MemoryBytes, app.NanoCPUs = 256<<20, 5e8
	app.RunAsUser = "1001:1001"
	app.NoNewPrivileges, app.ReadOnlyRootFilesystem = true, true
	app.DropCapabilities = []string{"NET_RAW"}
	app.AddCapabilities = []string{"NET_ADMIN"}
	app.Devices = []string{"/dev/net/tun"}
	app.HealthcheckType = models.HealthcheckCommand
	app.HealthcheckCommand = "true"
	app.HealthcheckIntervalSeconds, app.HealthcheckTimeoutSeconds, app.HealthcheckRetries = 10, 5, 3
	return &specHarness{h: h, db: db, fake: fake, app: app, dep: dep}
}

func (s *specHarness) publish(t *testing.T) {
	t.Helper()
	if err := s.h.portBindings.Create(&models.PortBinding{WorkspaceID: 7, ApplicationID: s.app.ID,
		ContainerPort: 80, Protocol: "tcp", HostPort: 8080, Status: models.PortBindingApproved}); err != nil {
		t.Fatal(err)
	}
}

func (s *specHarness) run(t *testing.T) docker.RunSpec {
	t.Helper()
	s.h.run(context.Background(), s.app, s.dep)
	if len(s.fake.specs) != 1 {
		t.Fatalf("created %d containers, want 1 (error %q)", len(s.fake.specs), s.dep.Error)
	}
	return s.fake.specs[0]
}

func stableSpec() docker.RunSpec {
	return docker.RunSpec{
		Name:             "mb-app-x-1-1",
		Image:            "nginx:2",
		Hostname:         "mb-app-x-1",
		Env:              []string{"A=1"},
		Entrypoint:       []string{"/entry"},
		Cmd:              []string{"serve"},
		Labels:           map[string]string{"team": "core", docker.LabelApp: "1", docker.LabelDeployment: "1", docker.LabelWorkspace: "7"},
		Networks:         []string{"ws-net"},
		NetworkAliases:   []string{"mb-app-x-1"},
		AliasesByNetwork: map[string][]string{"ws-net": {"web"}},
		Ports:            map[string]string{},
		PortBindIPs:      map[string]string{},
		Mounts:           map[string]string{"data": "/data"},
		NoCopyVolumes:    true,
		ReadOnlyMounts:   []string{"data"},
		Binds:            []docker.BindMount{{Source: "/srv/files", Target: "/files", ReadOnly: true}},
		MemoryBytes:      256 << 20,
		NanoCPUs:         5e8,
		RestartPolicy:    "always",
		Healthcheck: &docker.HealthcheckSpec{
			Test: []string{"CMD-SHELL", "true"}, Interval: 10 * time.Second, Timeout: 5 * time.Second, Retries: 3,
		},
		User:            "1001:1001",
		NoNewPrivileges: true,
		CapDrop:         []string{"NET_RAW"},
		CapAdd:          []string{"NET_ADMIN"},
		Devices:         []string{"/dev/net/tun"},
		ReadOnlyRootfs:  true,
	}
}

func assertSpec(t *testing.T, got, want docker.RunSpec) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("spec\n got %+v\nwant %+v", got, want)
	}
}

func assertSteps(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("steps\n got %q\nwant %q", got, want)
	}
}

func TestDeployRunSpecRolling(t *testing.T) {
	s := newSpecHarness(t, models.DeployRolling)
	assertSpec(t, s.run(t), stableSpec())
	assertSteps(t, s.fake.steps, "pull nginx:2", "chown -R 1001:1001 /data", "run mb-app-x-1-1", "stop old", "remove old")
	if s.dep.Status != models.DeploymentSucceeded || s.dep.ContainerID != "new" {
		t.Fatalf("deployment = %s container %q", s.dep.Status, s.dep.ContainerID)
	}
}

// Siblings and published host ports must stay on the stable container.
func TestDeployRunSpecCanary(t *testing.T) {
	s := newSpecHarness(t, models.DeployCanary)
	s.publish(t)
	s.app.CanaryWeight = 100

	want := stableSpec()
	want.Hostname = "mb-app-x-1" + models.CanaryAliasSuffix
	want.NetworkAliases = []string{want.Hostname}
	want.AliasesByNetwork = map[string][]string{}
	assertSpec(t, s.run(t), want)
	if slices.Contains(s.fake.steps, "stop old") {
		t.Fatal("a canary must leave the stable container running")
	}
}

func TestDeployRunSpecRecreateStopsPreviousFirst(t *testing.T) {
	s := newSpecHarness(t, models.DeployRecreate)
	assertSpec(t, s.run(t), stableSpec())
	assertSteps(t, s.fake.steps[:4], "pull nginx:2", "stop old", "remove old", "chown -R 1001:1001 /data")
}

func TestDeployRunSpecPublishedPortForcesRecreate(t *testing.T) {
	s := newSpecHarness(t, models.DeployRolling)
	s.publish(t)
	want := stableSpec()
	want.Ports = map[string]string{"80/tcp": "8080"}
	assertSpec(t, s.run(t), want)
	assertSteps(t, s.fake.steps[:3], "pull nginx:2", "stop old", "remove old")
	if s.dep.Strategy != models.DeployRecreate {
		t.Fatalf("strategy = %s, want recreate", s.dep.Strategy)
	}
}

func TestDeployRunSpecGPU(t *testing.T) {
	s := newSpecHarness(t, models.DeployRolling)
	gpus := &gpuFake{}
	s.h.gpu = gpus
	s.app.GPUCount = 1

	want := stableSpec()
	want.GPUs = []docker.GPURequest{{DeviceIDs: []string{"GPU-a"}, Capabilities: [][]string{{"gpu"}}}}
	want.Labels[docker.LabelGPUs] = gpuLabel(want.GPUs)
	assertSpec(t, s.run(t), want)
	if gpus.released == 0 {
		t.Fatal("the node's GPU lock was not released")
	}
}

func TestDeployRunSpecStackRouteAndHTTPProbe(t *testing.T) {
	s := newSpecHarness(t, models.DeployRolling)
	if err := s.db.Create(&models.Route{WorkspaceID: 7, ApplicationID: s.app.ID, Name: "web"}).Error; err != nil {
		t.Fatal(err)
	}
	s.h.runtimeBuilder.routes = repositories.NewRouteRepository(s.db)
	s.app.Stack = &models.Stack{ID: 3, Name: "shop", DockerName: "mb-shop", DockerNetwork: "stack-net"}
	s.app.HealthcheckType = models.HealthcheckHTTP
	s.app.HealthcheckHTTPPath = "/up"
	s.app.ReadOnlyRootFilesystem = false

	want := stableSpec()
	want.ReadOnlyRootfs = false
	want.Networks = []string{node.AppNetwork, "ws-net", "stack-net"}
	want.AliasesByNetwork["stack-net"] = []string{"web"}
	want.Labels[docker.LabelStack] = "3"
	want.Labels["com.docker.compose.project"] = "mb-shop"
	want.Labels["com.docker.compose.service"] = "web"
	want.Healthcheck.Test = []string{"CMD-SHELL", shellHTTPProbe(80, "/up")}
	want.Files = withBinaryHTTPProbe(s.app, want.Healthcheck, nil, "amd64", false)
	assertSpec(t, s.run(t), want)
}

func TestDeployBuildpackKeepsTheLauncher(t *testing.T) {
	s := newSpecHarness(t, models.DeployRolling)
	p, err := s.h.prepareReplica(context.Background(), s.app, s.dep, replicaRun{image: "nginx:2", buildMethod: models.BuildBuildpack})
	if err != nil {
		t.Fatal(err)
	}
	if p.cmd != nil || p.entrypoint != nil || !slices.Contains(p.rc.Env, "PORT=80") {
		t.Fatalf("cmd %v entrypoint %v env %v", p.cmd, p.entrypoint, p.rc.Env)
	}
}

func TestDeployRemovesAContainerThatFailedToStart(t *testing.T) {
	s := newSpecHarness(t, models.DeployRolling)
	s.fake.runErr = errors.New("port is already allocated")
	s.run(t)
	assertSteps(t, s.fake.steps[2:], "run mb-app-x-1-1", "remove new")
	if s.dep.Error != "run container: port is already allocated" {
		t.Fatalf("error = %q", s.dep.Error)
	}
}

func TestDeployRemovesAnUnhealthyContainer(t *testing.T) {
	s := newSpecHarness(t, models.DeployRolling)
	s.fake.state.Health = "unhealthy"
	s.run(t)
	assertSteps(t, s.fake.steps[2:], "run mb-app-x-1-1", "logs", "remove new")
	if s.dep.Status != models.DeploymentFailed {
		t.Fatalf("status = %s, want failed", s.dep.Status)
	}
}

type serverClients struct {
	docker.Client
	asked []uint
}

func (c *serverClients) For(id uint) (docker.Client, error) {
	c.asked = append(c.asked, id)
	return c.Client, nil
}

func (*serverClients) LocalID() uint { return 0 }

func TestReplicaUsesItsOwnServerThroughout(t *testing.T) {
	s := newSpecHarness(t, models.DeployRolling)
	clients, gpus := &serverClients{Client: s.fake}, &gpuFake{}
	s.h.clients, s.h.gpu = clients, gpus
	s.app.ServerID, s.app.GPUCount = 1, 1
	s.fake.state.Health = "unhealthy"
	ctx := context.Background()

	p, err := s.h.prepareReplica(ctx, s.app, s.dep, replicaRun{serverID: 2, image: "nginx:2", uid: "r-1"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.h.runReplica(ctx, s.dep, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.h.awaitReplica(ctx, s.dep, p, id); err == nil {
		t.Fatal("an unhealthy replica must fail the gate")
	}
	for _, got := range append(clients.asked, gpus.servers...) {
		if got != 2 {
			t.Fatalf("servers used: docker %v gpu %v, want only 2", clients.asked, gpus.servers)
		}
	}
	if got := s.fake.specs[0].Labels[docker.LabelReplica]; got != "r-1" {
		t.Fatalf("replica label = %q, want r-1", got)
	}
	if s.app.ServerID != 1 {
		t.Fatalf("the app row was moved to server %d", s.app.ServerID)
	}
}
