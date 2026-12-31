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
	"encoding/base64"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
)

type fakeStore struct {
	mu        sync.Mutex
	servers   []models.Server
	system    map[uint]bool
	apps      []models.Application
	routed    map[uint]int64
	instances []models.DatabaseInstance
}

func (f *fakeStore) List() ([]models.Server, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]models.Server(nil), f.servers...), nil
}
func (f *fakeStore) FindByID(id uint) (*models.Server, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.servers {
		if f.servers[i].ID == id {
			s := f.servers[i]
			return &s, nil
		}
	}
	return nil, errors.New("not found")
}
func (f *fakeStore) SetProxyIsolation(id uint, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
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

type fakeClusters struct{ c models.Cluster }

func (f *fakeClusters) FindByID(id uint) (*models.Cluster, error) {
	if id != f.c.ID {
		return nil, errors.New("not found")
	}
	c := f.c
	return &c, nil
}
func (f *fakeClusters) UpdateColumns(_ uint, cols map[string]any) error {
	f.c.ProxyIsolationEnabled = cols["proxy_isolation_enabled"].(bool)
	return nil
}

type fakeDocker struct {
	docker.Client
	mu      sync.Mutex
	running *docker.Container
	runErr  error
	oneShot []string
}

func (f *fakeDocker) For(uint) (docker.Client, error) { return f, nil }
func (f *fakeDocker) InspectContainer(context.Context, string) (docker.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running == nil {
		return docker.Container{}, errors.New("no such container")
	}
	return *f.running, nil
}
func (f *fakeDocker) Engine(context.Context) (string, error)            { return docker.EngineDocker, nil }
func (f *fakeDocker) ImageExists(context.Context, string) (bool, error) { return true, nil }
func (f *fakeDocker) RemoveContainer(context.Context, string, bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = nil
	return nil
}
func (f *fakeDocker) RunContainer(_ context.Context, spec docker.RunSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.runErr != nil {
		return "", f.runErr
	}
	f.running = &docker.Container{Labels: spec.Labels, State: "running"}
	return "id", nil
}
func (f *fakeDocker) RunOneShot(_ context.Context, spec docker.RunSpec) (int, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.oneShot = append(f.oneShot, strings.Join(spec.Cmd, " "))
	return 0, "", nil
}

func (f *fakeDocker) Exec(context.Context, string, docker.ExecOptions) (docker.ExecStream, error) {
	return nil, errors.New("not answering")
}

func newTestService(store *fakeStore, dc *fakeDocker) *Service {
	return NewService(Deps{Clients: dc, Servers: store, Clusters: &fakeClusters{models.Cluster{ID: 1}}, Apps: store, Routes: store, Databases: store,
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
		{"swarm service lands anywhere in its cluster", models.Application{ServerID: 2, ClusterID: 1, RuntimeKind: models.RuntimeService, AddCapabilities: []string{"NET_RAW"}}, true},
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
	store := &fakeStore{servers: []models.Server{{ID: 1, IsLocal: true, ClusterID: 1}}}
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
	store := &fakeStore{servers: []models.Server{{ID: 1, IsLocal: true, ClusterID: 1}}}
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
	for _, script := range []string{guardScript, statusCommand, cleanupScript} {
		if out, err := exec.Command(sh, "-n", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
}

func TestGuardWithoutAProxyNetwork(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	functions, _, ok := strings.Cut(guardScript, "\n[ \"$MB_GATEWAY\" = 0 ] || c rm")
	if !ok {
		t.Fatal("the event loop moved")
	}
	for _, tt := range []struct {
		name, gateway, docker, join string
		want                        State
		reason                      string
	}{
		{"another node runs the gateway", "0", "up", "up", StateApplied, ""},
		{"the overlay cannot be joined", "0", "up", "down", StateWaiting, "could not join the ingress overlay: no such network"},
		{"this node should run a gateway", "1", "up", "up", StateWaiting, "proxy network was not found"},
		{"Docker is down", "0", "down", "down", StateWaiting, "proxy network was not found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			script := strings.NewReplacer("S=/tmp/status", "S="+dir+"/status", "/tmp/overlay.nft", dir+"/overlay.nft").Replace(functions) + `
h() {
  case "$*" in
    "docker network inspect"*|"docker inspect"*) return 1 ;;
    "docker network ls"*|"docker ps"*) [ "$DOCKER" = up ] ;;
    "docker run"*"--network miabi-ingress"*) [ "$JOIN" = up ] || { echo "no such network" >&2; return 1; }; touch "$DIR/joined" ;;
    *) return 0 ;;
  esac
}
o() { return 0; }
find_overlay() { [ ! -e "$DIR/joined" ] || echo "$DIR/joined"; }
sync >/dev/null
cat "$S"
[ ! -e "$DIR/joined" ] || echo "loaded=$(grep -c "table bridge" "$DIR/overlay.nft")"`
			cmd := exec.Command(sh, "-c", script)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "MB_NETWORK=miabi-proxy", "MB_OVERLAY=miabi-ingress", "MB_IMAGE=busybox", "MB_GATEWAY=" + tt.gateway,
				"MB_OVERLAY_RULES=" + base64.StdEncoding.EncodeToString([]byte(OverlayRuleset())), "DOCKER=" + tt.docker, "JOIN=" + tt.join, "DIR=" + dir}
			out, err := cmd.CombinedOutput()
			if err != nil && tt.want == StateApplied {
				t.Fatalf("%v: %s", err, out)
			}
			st := &Status{}
			parseStatus(string(out), time.Now(), st)
			if st.State != tt.want || !strings.Contains(st.Reason, tt.reason) || (tt.reason == "" && st.Reason != "") {
				t.Fatalf("state = %s (%q), want %s (%q)\n%s", st.State, st.Reason, tt.want, tt.reason, out)
			}
			if tt.want == StateApplied && !strings.Contains(string(out), "loaded=3") {
				t.Fatalf("reported as on without a filter on the overlay:\n%s", out)
			}
		})
	}
}

func TestGuardOnPodmanReadsTheBridgeFromPodman(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	functions, _, ok := strings.Cut(guardScript, "\n[ \"$MB_GATEWAY\" = 0 ] || c rm")
	if !ok {
		t.Fatal("the event loop moved")
	}
	dir := t.TempDir()
	script := strings.ReplaceAll(functions, "S=/tmp/status", "S="+dir+"/status") + `
h() {
  case "$*" in
    docker*) echo "ran docker" >&2; return 1 ;;
    "podman --remote --url unix:///run/podman/podman.sock network inspect miabi-proxy --format {{.Id}} {{.NetworkInterface}}") echo "abc podman3" ;;
    *) return 0 ;;
  esac
}
resolve() { GW=veth0 TR= UNRESOLVED=; }
load() { return 0; }
hold_overlay() { echo "touched the overlay" >&2; }
sync >/dev/null
cat "$S"`
	cmd := exec.Command(sh, "-c", script)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "MB_ENGINE=" + docker.EnginePodman, "MB_NETWORK=miabi-proxy", "MB_OVERLAY=miabi-ingress", "MB_GATEWAY=1"}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "bridge=podman3\n") || !strings.Contains(string(out), "state=applied\n") ||
		strings.Contains(string(out), "ran docker") || strings.Contains(string(out), "touched the overlay") {
		t.Fatalf("%v:\n%s", err, out)
	}
}

func TestInspectFormatMatchesTheGatewayNameOfBothEngines(t *testing.T) {
	f := inspectFormat([]string{"miabi-gateway"})
	for _, name := range []string{`"/miabi-gateway"`, `"miabi-gateway"`} {
		if !strings.Contains(f, name) {
			t.Errorf("%s is not matched: %s", name, f)
		}
	}
}

func TestParseStatus(t *testing.T) {
	now := time.Unix(1_000_100, 0)
	st := &Status{}
	parseStatus("state=applied\r\nreason=\r\nchecked=1000090\r\n\t\tcounter packets 42 bytes 2520 drop\r\n", now, st)
	if st.State != StateApplied || st.Reason != "" || st.Dropped != 42 || st.CheckedAt == nil {
		t.Fatalf("%+v", st)
	}
	parseStatus("state=applied\nchecked=1000090\ncounter packets 40 bytes 1 drop\ncounter packets 2 bytes 1 drop\n", now, st)
	if st.Dropped != 42 {
		t.Fatalf("dropped = %d, want the host's and the overlay's together", st.Dropped)
	}
	parseStatus("state=applied\nchecked=1\n", now, st)
	if st.State != StateUnknown {
		t.Fatalf("a stuck helper reads as %s", st.State)
	}
	parseStatus("", now, &Status{})
}

func TestClusterPolicyCoversBlockedAndLaterNodes(t *testing.T) {
	ctx := context.Background()
	store := &fakeStore{
		servers: []models.Server{{ID: 1, IsLocal: true, ClusterID: 1}, {ID: 2, ClusterID: 1}, {ID: 3, ClusterID: 2}},
		apps:    []models.Application{{ID: 5, Name: "vpn", ServerID: 2, ClusterID: 1, AddCapabilities: []string{"NET_ADMIN"}}},
		routed:  map[uint]int64{5: 1},
	}
	dc := &fakeDocker{}
	s := newTestService(store, dc)
	on := func() [3]bool {
		return [3]bool{store.servers[0].ProxyIsolationEnabled, store.servers[1].ProxyIsolationEnabled, store.servers[2].ProxyIsolationEnabled}
	}

	if err := s.SetClusterEnabled(ctx, 1, true); err != nil {
		t.Fatal(err)
	}
	if got := on(); got != [3]bool{true, false, false} {
		t.Fatalf("after enabling: %v; the blocked node and the other cluster must stay off", got)
	}
	var managed ClusterManagedError
	if err := s.SetEnabled(ctx, 1, false); !errors.As(err, &managed) {
		t.Fatalf("one node was turned off under a cluster policy: %v", err)
	}

	store.apps = nil
	store.servers = append(store.servers, models.Server{ID: 4, ClusterID: 1})
	for _, i := range []int{1, 2, 3} {
		srv := store.servers[i]
		s.OnConnect(ctx, &srv, dc)
	}
	if got := on(); got != [3]bool{true, true, false} || !store.servers[3].ProxyIsolationEnabled {
		t.Fatalf("after reconnect: %v, new node %v", got, store.servers[3].ProxyIsolationEnabled)
	}

	if err := s.SetClusterEnabled(ctx, 1, false); err != nil {
		t.Fatal(err)
	}
	if got := on(); got != [3]bool{} || store.servers[3].ProxyIsolationEnabled {
		t.Fatalf("after disabling: %v", got)
	}
	if err := s.SetClusterEnabled(ctx, 9, true); !errors.Is(err, ErrClusterNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestGapsAreOnlyNodesThatShouldBeIsolated(t *testing.T) {
	store := &fakeStore{
		servers: []models.Server{
			{ID: 1, Name: "blocked", ClusterID: 1},
			{ID: 2, Name: "silent", ClusterID: 1, ProxyIsolationEnabled: true},
			{ID: 3, Name: "offline", ClusterID: 1, ProxyIsolationEnabled: true, Status: models.ServerStatusOffline},
		},
		apps:   []models.Application{{ID: 5, Name: "vpn", ServerID: 1, ClusterID: 1, AddCapabilities: []string{"NET_ADMIN"}}},
		routed: map[uint]int64{5: 1},
	}
	s := newTestService(store, &fakeDocker{})
	gaps, err := s.Gaps(context.Background())
	if err != nil || len(gaps) != 2 || gaps[0].NodeID != 2 || !gaps[1].Unreachable {
		t.Fatalf("without a cluster policy: %+v, %v", gaps, err)
	}
	s.d.Clusters = &fakeClusters{models.Cluster{ID: 1, ProxyIsolationEnabled: true}}
	gaps, err = s.Gaps(context.Background())
	if err != nil || len(gaps) != 3 || !strings.Contains(gaps[0].Reason, "ws/vpn") {
		t.Fatalf("with a cluster policy: %+v, %v", gaps, err)
	}
}

func TestSwarmMembersWithoutAGatewayAreNotGaps(t *testing.T) {
	swarm := &models.Cluster{ID: 1, Mode: models.ClusterModeSwarm, ManagerServerID: 1}
	extra := &models.Server{ID: 3, ClusterID: 1, AdditionalGateway: true, Connectivity: models.ConnectivityEdgeGateway}
	if !hasGateway(swarm, &models.Server{ID: 1}) || hasGateway(swarm, &models.Server{ID: 2, ClusterID: 1}) || !hasGateway(swarm, extra) {
		t.Fatal("wrong gateway nodes in a swarm")
	}
	if !hasGateway(&models.Cluster{ID: 2, ManagerServerID: 1}, &models.Server{ID: 2}) {
		t.Fatal("every node outside a swarm has its own gateway")
	}
}

func TestOverlayRulesetTrustsOtherNodesButNotLocalTenants(t *testing.T) {
	r := OverlayRuleset()
	for _, want := range []string{`iifname "vxlan0" accept`, "iifname @gateways accept", "iifname @trusted accept"} {
		if !strings.Contains(r, want) {
			t.Errorf("missing %q:\n%s", want, r)
		}
	}
	if drop := strings.Index(r, "counter drop"); drop < 0 || strings.Contains(r[drop:], "accept") {
		t.Errorf("the drop is not last:\n%s", r)
	}
}

func TestHelperKnowsWhetherItsNodeHasAGateway(t *testing.T) {
	s := newTestService(&fakeStore{}, &fakeDocker{})
	with, without := s.spec(&models.Server{ID: 1}, true, docker.EngineDocker), s.spec(&models.Server{ID: 1}, false, docker.EngineDocker)
	if !strings.Contains(strings.Join(with.Env, " "), "MB_GATEWAY=1") || !strings.Contains(strings.Join(without.Env, " "), "MB_GATEWAY=0") {
		t.Fatal("wrong gateway expectation")
	}
	if with.Labels[docker.LabelSpecHash] == without.Labels[docker.LabelSpecHash] {
		t.Fatal("moving the gateway would not redeploy the helper")
	}
}
