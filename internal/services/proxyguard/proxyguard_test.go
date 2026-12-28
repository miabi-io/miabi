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

package proxyguard

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
)

type fakeStore struct {
	servers   []models.Server
	system    map[uint]bool
	apps      []models.Application
	routed    map[uint]int64
	instances []models.DatabaseInstance
}

func (f *fakeStore) List() ([]models.Server, error) { return f.servers, nil }
func (f *fakeStore) FindByID(id uint) (*models.Server, error) {
	for i := range f.servers {
		if f.servers[i].ID == id {
			s := f.servers[i]
			return &s, nil
		}
	}
	return nil, errors.New("not found")
}
func (f *fakeStore) SetProxyIsolation(id uint, on bool) error {
	for i := range f.servers {
		if f.servers[i].ID == id {
			f.servers[i].ProxyIsolationEnabled = on
		}
	}
	return nil
}
func (f *fakeStore) ListWithGrants() ([]models.Application, error)        { return f.apps, nil }
func (f *fakeStore) CountByApp(id uint) (int64, error)                    { return f.routed[id], nil }
func (f *fakeStore) ListAllInstances() ([]models.DatabaseInstance, error) { return f.instances, nil }

type fakeWorkspaces struct{ system map[uint]bool }

func (f fakeWorkspaces) FindByID(id uint) (*models.Workspace, error) {
	return &models.Workspace{ID: id, Name: "ws", System: f.system[id]}, nil
}

type fakeDocker struct {
	docker.Client
	running *docker.Container
	runErr  error
	oneShot []string
}

func (f *fakeDocker) For(uint) (docker.Client, error) { return f, nil }
func (f *fakeDocker) InspectContainer(context.Context, string) (docker.Container, error) {
	if f.running == nil {
		return docker.Container{}, errors.New("no such container")
	}
	return *f.running, nil
}
func (f *fakeDocker) ImageExists(context.Context, string) (bool, error) { return true, nil }
func (f *fakeDocker) RemoveContainer(context.Context, string, bool) error {
	f.running = nil
	return nil
}
func (f *fakeDocker) RunContainer(_ context.Context, spec docker.RunSpec) (string, error) {
	if f.runErr != nil {
		return "", f.runErr
	}
	f.running = &docker.Container{Labels: spec.Labels, State: "running"}
	return "id", nil
}
func (f *fakeDocker) RunOneShot(_ context.Context, spec docker.RunSpec) (int, string, error) {
	f.oneShot = append(f.oneShot, strings.Join(spec.Cmd, " "))
	return 0, "", nil
}

func newTestService(store *fakeStore, dc *fakeDocker) *Service {
	return NewService(Deps{Clients: dc, Servers: store, Apps: store, Routes: store, Databases: store,
		Workspaces: fakeWorkspaces{store.system}})
}

func TestPolicyRefusesForgingCapabilitiesOnlyWhereIsolated(t *testing.T) {
	servers := &fakeStore{servers: []models.Server{
		{ID: 1, IsLocal: true, ClusterID: 1, ProxyIsolationEnabled: true},
		{ID: 2, ClusterID: 1},
		{ID: 3, ClusterID: 2},
	}}
	p := NewPolicy(servers, fakeWorkspaces{map[uint]bool{9: true}})
	tests := []struct {
		name    string
		app     models.Application
		refused bool
	}{
		{"NET_RAW on the isolated node", models.Application{ServerID: 1, AddCapabilities: []string{"NET_RAW"}}, true},
		{"another spelling", models.Application{ServerID: 1, AddCapabilities: []string{"cap_net_admin"}}, true},
		{"local node by zero id", models.Application{AddCapabilities: []string{"NET_ADMIN"}}, true},
		{"harmless capability", models.Application{ServerID: 1, AddCapabilities: []string{"SYS_NICE"}}, false},
		{"node without isolation", models.Application{ServerID: 2, ClusterID: 1, AddCapabilities: []string{"NET_RAW"}}, false},
		{"replicas can land on the isolated node", models.Application{ServerID: 2, ClusterID: 1, Replicas: 2, AddCapabilities: []string{"NET_RAW"}}, true},
		{"replicas in another cluster", models.Application{ServerID: 3, ClusterID: 2, Replicas: 2, AddCapabilities: []string{"NET_RAW"}}, false},
		{"swarm service", models.Application{ServerID: 1, RuntimeKind: models.RuntimeService, AddCapabilities: []string{"NET_RAW"}}, false},
		{"system workspace", models.Application{ServerID: 1, WorkspaceID: 9, AddCapabilities: []string{"NET_ADMIN"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var refused *models.RoutedCapabilityError
			if got := errors.As(p.CheckRouted(&tt.app), &refused); got != tt.refused {
				t.Fatalf("refused = %v, want %v", got, tt.refused)
			}
		})
	}
}

func TestEnableIsBlockedByWorkloadsThatWouldBreak(t *testing.T) {
	store := &fakeStore{
		servers: []models.Server{{ID: 1, IsLocal: true}},
		apps: []models.Application{
			{ID: 5, Name: "vpn", ServerID: 1, AddCapabilities: []string{"NET_ADMIN"}},
			{ID: 6, Name: "unrouted", ServerID: 1, AddCapabilities: []string{"NET_ADMIN"}},
		},
		routed:    map[uint]int64{5: 1},
		instances: []models.DatabaseInstance{{ID: 7, Name: "legacy"}, {ID: 8, Name: "ok", NetworkName: "mb-ws1-a"}},
	}
	dc := &fakeDocker{}
	err := newTestService(store, dc).SetEnabled(context.Background(), 1, true)
	var blocked *BlockedError
	if !errors.As(err, &blocked) || len(blocked.Blockers) != 2 {
		t.Fatalf("err = %v", err)
	}
	if blocked.Blockers[0].ID != 5 || blocked.Blockers[1].ID != 7 {
		t.Fatalf("blockers = %+v", blocked.Blockers)
	}
	if store.servers[0].ProxyIsolationEnabled || dc.running != nil {
		t.Fatal("a refused enable must change nothing")
	}
}

func TestEnableAndDisable(t *testing.T) {
	store := &fakeStore{servers: []models.Server{{ID: 1, IsLocal: true}}}
	dc := &fakeDocker{}
	s := newTestService(store, dc)
	if err := s.SetEnabled(context.Background(), 1, true); err != nil {
		t.Fatal(err)
	}
	if !store.servers[0].ProxyIsolationEnabled || dc.running == nil {
		t.Fatal("isolation is not on")
	}
	// Someone removed the helper by hand: its table is still loaded and must go too.
	dc.running = nil
	if err := s.SetEnabled(context.Background(), 1, false); err != nil {
		t.Fatal(err)
	}
	if store.servers[0].ProxyIsolationEnabled || len(dc.oneShot) != 1 || !strings.Contains(dc.oneShot[0], "delete table bridge "+Table) {
		t.Fatalf("not cleaned up: %v", dc.oneShot)
	}
}

func TestFailedEnableIsRolledBack(t *testing.T) {
	store := &fakeStore{servers: []models.Server{{ID: 1, IsLocal: true}}}
	if err := newTestService(store, &fakeDocker{runErr: errors.New("boom")}).SetEnabled(context.Background(), 1, true); err == nil {
		t.Fatal("want an error")
	}
	if store.servers[0].ProxyIsolationEnabled {
		t.Fatal("the switch stayed on without a helper")
	}
}

func TestRulesetCoversOnlyTheProxyBridgeAndDropsLast(t *testing.T) {
	r := Ruleset()
	if !strings.HasPrefix(r, "table bridge "+Table+" {}\ndelete table bridge "+Table) {
		t.Error("the load is not an atomic replace")
	}
	skip, drop := strings.Index(r, `meta ibrname != "`+bridgeVar+`" accept`), strings.Index(r, "counter drop")
	if skip < 0 || drop < skip || strings.Contains(r[drop:], "accept") {
		t.Errorf("rule order:\n%s", r)
	}
	if noise := strings.Index(r, "meta pkttype { broadcast, multicast } drop"); noise < 0 || noise > drop {
		t.Error("multicast noise is counted as blocked traffic")
	}
}

func TestInspectFormatExcludesTenantContainersFirst(t *testing.T) {
	f := inspectFormat([]string{"miabi-gateway"})
	for _, l := range tenantLabels {
		if i := strings.Index(f, l+`"`); i < 0 || i > strings.Index(f, "gateway {{.State.Pid}}") {
			t.Errorf("label %s is not checked before trust is given", l)
		}
	}
}

func TestGuardScriptIsValidShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	// Docker prints "<no value>" for a missing option, which would pass as a bridge name.
	if !strings.Contains(guardScript, `{{with index .Options "com.docker.network.bridge.name"}}`) {
		t.Error("the bridge name option is printed without a guard")
	}
	if out, err := exec.Command(sh, "-n", "-c", guardScript).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestParseStatus(t *testing.T) {
	now := time.Unix(1_000_100, 0)
	st := &Status{}
	parseStatus("state=applied\r\nreason=\r\nchecked=1000090\r\n\t\tcounter packets 42 bytes 2520 drop\r\n", now, st)
	if st.State != StateApplied || st.Reason != "" || st.Dropped != 42 || st.CheckedAt == nil {
		t.Fatalf("%+v", st)
	}
	parseStatus("state=applied\nchecked=1\n", now, st)
	if st.State != StateUnknown {
		t.Fatalf("a stuck helper reads as %s", st.State)
	}
	parseStatus("", now, &Status{})
}
