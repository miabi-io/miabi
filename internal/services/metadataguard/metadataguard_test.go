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

package metadataguard

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
)

func TestRulesetBlocksMetadataButNotDNS(t *testing.T) {
	r := Ruleset()
	for _, want := range []string{
		"table inet " + Table + " {}\ndelete table inet " + Table,
		"169.254.0.0/16", "168.63.129.16", "100.100.100.200", "fd00:ec2::254",
		"hook forward",
		`iifname "br-*" ip daddr @metadata4 counter drop`,
		`iifname "podman*" ip daddr @metadata4 counter drop`,
		`iifname "docker0" ip6 daddr @metadata6 counter drop`,
		`iifname "docker_gwbridge" ip daddr @metadata4 meta l4proto { tcp, udp } th dport 53 accept`,
	} {
		if !strings.Contains(r, want) {
			t.Errorf("ruleset is missing %q:\n%s", want, r)
		}
	}
	// The DNS exception must come before the drop, or it never matches.
	if strings.Index(r, `iifname "br-*" ip daddr @metadata4 meta l4proto`) > strings.Index(r, `iifname "br-*" ip daddr @metadata4 counter drop`) {
		t.Error("DNS accept is after the drop")
	}
	// Only container-forwarded traffic: the host's own access (cloud agents, control plane) must be untouched.
	if strings.Contains(r, "hook input") || strings.Contains(r, "hook output") {
		t.Error("ruleset touches the host's own traffic")
	}
}

func ptr(b bool) *bool { return &b }

func TestSpecIsHostNetworkedAndMinimal(t *testing.T) {
	spec := NewService(nil, nil, nil, ptr(true)).spec()
	if spec.NetworkMode != "host" || spec.RestartPolicy != "always" {
		t.Fatalf("network=%q restart=%q", spec.NetworkMode, spec.RestartPolicy)
	}
	if strings.Join(spec.CapDrop, ",") != "ALL" || strings.Join(spec.CapAdd, ",") != "NET_ADMIN,SYS_CHROOT" {
		t.Fatalf("caps drop=%v add=%v", spec.CapDrop, spec.CapAdd)
	}
	if len(spec.Binds) != 1 || !spec.Binds[0].ReadOnly || spec.Binds[0].Source != "/" {
		t.Fatalf("binds = %+v", spec.Binds)
	}
	// Housekeeping treats anything with a role as platform infrastructure and never removes it.
	if spec.Labels[docker.LabelRole] != docker.RoleMetadataGuard || spec.Labels[docker.LabelSpecHash] == "" {
		t.Fatalf("labels = %v", spec.Labels)
	}
}

type fakeDocker struct {
	docker.Client
	current *docker.Container
	runs    int
	removes int
	oneShot []string
}

var errNoContainer = errors.New("no such container")

func (f *fakeDocker) InspectContainer(context.Context, string) (docker.Container, error) {
	if f.current == nil {
		return docker.Container{}, errNoContainer
	}
	return *f.current, nil
}
func (f *fakeDocker) ImageExists(context.Context, string) (bool, error) { return true, nil }
func (f *fakeDocker) RemoveContainer(context.Context, string, bool) error {
	f.removes++
	return nil
}
func (f *fakeDocker) RunContainer(_ context.Context, spec docker.RunSpec) (string, error) {
	f.runs++
	f.current = &docker.Container{Labels: spec.Labels, State: "running"}
	return "id", nil
}
func (f *fakeDocker) RunOneShot(_ context.Context, spec docker.RunSpec) (int, string, error) {
	f.oneShot = append(f.oneShot, strings.Join(spec.Cmd, " "))
	return 0, "", nil
}

func TestEnsureLeavesAMatchingGuardAlone(t *testing.T) {
	s := NewService(nil, nil, nil, ptr(true))
	dc := &fakeDocker{}
	for i := 0; i < 3; i++ {
		if err := s.Ensure(context.Background(), &models.Server{Name: "edge"}, dc); err != nil {
			t.Fatal(err)
		}
	}
	if dc.runs != 1 {
		t.Fatalf("runs = %d, want 1: a running guard with the same spec must not be recreated", dc.runs)
	}

	dc.current.Labels = map[string]string{docker.LabelSpecHash: "older"}
	if err := s.Ensure(context.Background(), &models.Server{Name: "edge"}, dc); err != nil {
		t.Fatal(err)
	}
	if dc.runs != 2 {
		t.Fatalf("runs = %d, want 2: a changed spec must be redeployed", dc.runs)
	}
}

func TestDisabledRemovesGuardAndTable(t *testing.T) {
	s := NewService(nil, nil, nil, ptr(false))
	dc := &fakeDocker{}
	if err := s.Ensure(context.Background(), &models.Server{Name: "edge"}, dc); err != nil {
		t.Fatal(err)
	}
	if dc.removes != 0 || len(dc.oneShot) != 0 {
		t.Fatal("a node without a guard must not be touched")
	}

	dc.current = &docker.Container{State: "running"}
	if err := s.Ensure(context.Background(), &models.Server{Name: "edge"}, dc); err != nil {
		t.Fatal(err)
	}
	if dc.removes != 1 || len(dc.oneShot) != 1 || !strings.Contains(dc.oneShot[0], "nft delete table inet "+Table) {
		t.Fatalf("removes=%d oneShot=%v", dc.removes, dc.oneShot)
	}
}

func (f *fakeDocker) For(uint) (docker.Client, error) { return f, nil }

type fakeClusters struct {
	c   models.Cluster
	err error
}

func (f *fakeClusters) FindByID(uint) (*models.Cluster, error) { return &f.c, f.err }
func (f *fakeClusters) UpdateColumns(_ uint, cols map[string]any) error {
	f.c.MetadataGuardEnabled = cols["metadata_guard_enabled"].(bool)
	return nil
}

type fakeServers []models.Server

func (f fakeServers) List() ([]models.Server, error) { return f, nil }

func TestClusterSwitch(t *testing.T) {
	ctx := context.Background()
	dc := &fakeDocker{}
	clusters := &fakeClusters{c: models.Cluster{ID: 1}}
	s := NewService(dc, fakeServers{{ID: 1, ClusterID: 1}, {ID: 2, ClusterID: 2}}, clusters, nil)

	if err := s.SetClusterEnabled(ctx, 1, true); err != nil {
		t.Fatal(err)
	}
	if dc.runs != 1 || !clusters.c.MetadataGuardEnabled {
		t.Fatalf("runs = %d, want only the cluster's own node", dc.runs)
	}

	// A database hiccup must not read as "switched off" and strip the guard.
	clusters.err = errors.New("db down")
	if err := s.Ensure(ctx, &models.Server{ClusterID: 1}, dc); err == nil || dc.current == nil {
		t.Fatalf("err = %v, guard = %v", err, dc.current)
	}
	clusters.err = nil

	removes := dc.removes
	if err := s.SetClusterEnabled(ctx, 1, false); err != nil {
		t.Fatal(err)
	}
	if dc.removes != removes+1 || len(dc.oneShot) == 0 {
		t.Fatalf("removes=%d oneShot=%v", dc.removes, dc.oneShot)
	}
}

func TestEnvironmentOverridesTheClusterSwitch(t *testing.T) {
	clusters := &fakeClusters{c: models.Cluster{ID: 1, MetadataGuardEnabled: true}}
	s := NewService(&fakeDocker{}, fakeServers{{ID: 1, ClusterID: 1}}, clusters, ptr(false))
	st, err := s.ClusterStatus(context.Background(), 1)
	if err != nil || st.Enabled || !st.EnvManaged {
		t.Fatalf("%+v, %v", st, err)
	}
	var managed EnvManagedError
	if err := s.SetClusterEnabled(context.Background(), 1, false); !errors.As(err, &managed) {
		t.Fatalf("err = %v", err)
	}
}

func TestParseStatus(t *testing.T) {
	for _, tt := range []struct {
		out     string
		state   State
		dropped int64
	}{
		{"iifname \"docker0\" counter packets 3 bytes 180 drop\r\niifname \"br-*\" counter packets 4 bytes 240 drop\r\nstate=applied\r\n", StateApplied, 7},
		{"state=unsupported\r\n", StateUnsupported, 0},
		{"", StateFailed, 0},
	} {
		st := &NodeStatus{}
		parseStatus(tt.out, st)
		if st.State != tt.state || st.Dropped != tt.dropped {
			t.Errorf("%q: %+v", tt.out, st)
		}
	}
}
