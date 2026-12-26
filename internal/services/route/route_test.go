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

package route

import (
	"slices"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

func TestBackendsForNoCanary(t *testing.T) {
	app := &models.Application{ID: 5}
	b := aliasBackends(app, 8080, "http")
	if len(b) != 1 {
		t.Fatalf("expected 1 backend, got %d", len(b))
	}
	if b[0].Endpoint != "http://mb-app-5:8080" || b[0].Weight != 0 {
		t.Errorf("unexpected stable backend: %+v", b[0])
	}
}

func TestBackendsForHTTPSScheme(t *testing.T) {
	app := &models.Application{ID: 5}
	b := aliasBackends(app, 8443, "https")
	if b[0].Endpoint != "https://mb-app-5:8443" {
		t.Errorf("https scheme not applied: %+v", b[0])
	}
}

func TestBackendsForCanarySplit(t *testing.T) {
	relID := uint(9)
	app := &models.Application{ID: 5, CanaryReleaseID: &relID, CanaryWeight: 20}
	b := aliasBackends(app, 80, "http")
	if len(b) != 2 {
		t.Fatalf("expected 2 backends, got %d", len(b))
	}
	if b[0].Endpoint != "http://mb-app-5:80" || b[0].Weight != 80 {
		t.Errorf("unexpected stable backend: %+v", b[0])
	}
	if b[1].Endpoint != "http://mb-app-5-canary:80" || b[1].Weight != 20 {
		t.Errorf("unexpected canary backend: %+v", b[1])
	}
}

func TestBackendsForCanaryZeroWeightIgnored(t *testing.T) {
	relID := uint(9)
	app := &models.Application{ID: 5, CanaryReleaseID: &relID, CanaryWeight: 0}
	if b := aliasBackends(app, 80, "http"); len(b) != 1 {
		t.Fatalf("expected single backend when weight is 0, got %d", len(b))
	}
}

func TestPortScheme(t *testing.T) {
	app := &models.Application{Ports: []models.AppPort{
		{ContainerPort: 8080, Scheme: "http"},
		{ContainerPort: 8443, Scheme: "https"},
	}}
	if s := portScheme(app, 8443); s != "https" {
		t.Errorf("portScheme(8443) = %q, want https", s)
	}
	if s := portScheme(app, 8080); s != "http" {
		t.Errorf("portScheme(8080) = %q, want http", s)
	}
	if s := portScheme(app, 9999); s != "http" { // undeclared → default http
		t.Errorf("portScheme(undeclared) = %q, want http", s)
	}
}

func TestSanitizeBase(t *testing.T) {
	cases := map[string]string{
		"apps.example.com":    "apps.example.com",
		"*.apps.example.com":  "apps.example.com",
		".apps.example.com":   "apps.example.com",
		"  Apps.Example.COM ": "apps.example.com",
		"":                    "",
	}
	for in, want := range cases {
		if got := sanitizeBase(in); got != want {
			t.Errorf("sanitizeBase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAliasToken(t *testing.T) {
	if got := aliasToken("mb-app-eqi3tlf2-11"); got != "eqi3tlf2" {
		t.Errorf("aliasToken = %q, want eqi3tlf2", got)
	}
	if got := aliasToken(""); got != "" {
		t.Errorf("aliasToken(\"\") = %q, want \"\"", got)
	}
}

func TestPrimaryPort(t *testing.T) {
	// app's declared port wins when selected.
	if p := primaryPort(8080, map[int]bool{8080: true, 9000: true}); p != 8080 {
		t.Errorf("primaryPort = %d, want 8080", p)
	}
	// else the lowest selected port.
	if p := primaryPort(80, map[int]bool{9000: true, 8080: true}); p != 8080 {
		t.Errorf("primaryPort = %d, want 8080", p)
	}
}

func TestPartitionGeneratedOrphans(t *testing.T) {
	app := &models.Application{
		Port:  8080,
		Ports: []models.AppPort{{ContainerPort: 8080}, {ContainerPort: 9090}},
	}
	routes := []models.Route{
		{ID: 1, TargetPort: 8080, Generated: true},  // valid generated (primary)
		{ID: 2, TargetPort: 9090, Generated: true},  // valid generated (declared)
		{ID: 3, TargetPort: 3000, Generated: true},  // orphan: port no longer exposed
		{ID: 4, TargetPort: 3000, Generated: false}, // user route on same dead port: kept
	}
	keep, orphans := partitionGeneratedOrphans(app, routes)

	if len(orphans) != 1 || orphans[0].ID != 3 {
		t.Fatalf("orphans = %v, want only route 3", ids(orphans))
	}
	gotKeep := ids(keep)
	if len(gotKeep) != 3 || gotKeep[0] != 1 || gotKeep[1] != 2 || gotKeep[2] != 4 {
		t.Fatalf("kept = %v, want [1 2 4]", gotKeep)
	}
}

func TestPartitionGeneratedOrphansNoPorts(t *testing.T) {
	app := &models.Application{}
	routes := []models.Route{
		{ID: 1, TargetPort: 8080, Generated: true},
		{ID: 2, TargetPort: 8080, Generated: false},
	}
	keep, orphans := partitionGeneratedOrphans(app, routes)
	if len(orphans) != 1 || orphans[0].ID != 1 {
		t.Fatalf("orphans = %v, want only route 1", ids(orphans))
	}
	if got := ids(keep); len(got) != 1 || got[0] != 2 {
		t.Fatalf("kept = %v, want [2]", got)
	}
}

func ids(rs []models.Route) []uint {
	out := make([]uint, len(rs))
	for i := range rs {
		out[i] = rs[i].ID
	}
	return out
}

type fakeCluster struct {
	on      bool
	gateway *models.Cluster
	// defaultID is the default cluster's id; ingress holds each cluster's public IP.
	defaultID uint
	ingress   map[uint]string
}

func (f fakeCluster) IsSwarm(uint) bool { return f.on }

func (f fakeCluster) OwnGateway(id uint) (*models.Cluster, bool) {
	return f.gateway, f.gateway != nil && f.gateway.ID == id
}

func (f fakeCluster) IsDefaultCluster(id uint) bool {
	return id == models.DefaultClusterID || id == f.defaultID
}

func (f fakeCluster) IngressAddress(id uint) models.PublicAddress {
	if f.gateway != nil && f.gateway.ID == id {
		return f.gateway.PublicAddress()
	}
	if f.IsDefaultCluster(id) {
		id = f.defaultID
	}
	return models.PublicAddress{IPv4: f.ingress[id]}
}

// Regression: the old host-port upstream named one container, so a canary got 0% of traffic.
func TestCanaryWeightSplitsTheAliasUpstream(t *testing.T) {
	rel := uint(9)
	app := &models.Application{Alias: "mb-app-tok-7", CanaryReleaseID: &rel, CanaryWeight: 20}

	b := aliasBackends(app, 80, "http")
	if len(b) != 2 {
		t.Fatalf("want a weighted stable+canary split, got %d backend(s): %+v", len(b), b)
	}
	if b[0].Weight != 80 || b[1].Weight != 20 {
		t.Errorf("canary weights lost: got stable=%d canary=%d, want 80/20", b[0].Weight, b[1].Weight)
	}
}

func TestBackendsOfReplicas(t *testing.T) {
	relID := uint(9)
	app := &models.Application{ID: 5, ReplicaAliases: []string{"a", "b", "c"}}
	b := aliasBackends(app, 80, "http")
	if len(b) != 3 || b[0].Endpoint != "http://a:80" || b[2].Endpoint != "http://c:80" {
		t.Fatalf("backends = %+v, want one per replica", b)
	}

	app.CanaryReleaseID, app.CanaryWeight, app.CanaryReplicaAliases = &relID, 10, []string{"x", "y"}
	stable, canary := 0, 0
	for i, be := range aliasBackends(app, 80, "http") {
		if i < 3 {
			stable += be.Weight
		} else {
			canary += be.Weight
		}
	}
	if canary*100 != 10*(stable+canary) {
		t.Errorf("canary gets %d of %d, want 10%%", canary, stable+canary)
	}
}

func TestSplitReplicasPrefersHealthyOnes(t *testing.T) {
	rep := func(alias string, state models.ReplicaState, canary bool) models.AppReplica {
		return models.AppReplica{Alias: alias, State: state, Canary: canary, DesiredState: models.ReplicaDesiredRunning}
	}
	leaving := rep("leaving", models.ReplicaRunning, false)
	leaving.DesiredState = models.ReplicaDesiredShutdown
	rows := []models.AppReplica{rep("ok", models.ReplicaRunning, false), rep("sick", models.ReplicaUnhealthy, false),
		rep("new", models.ReplicaStarting, false), leaving, rep("canary", models.ReplicaRunning, true)}
	canary, stable := splitReplicas(rows)
	if !slices.Equal(stable, []string{"ok"}) || !slices.Equal(canary, []string{"canary"}) {
		t.Errorf("stable = %v, canary = %v", stable, canary)
	}
	if _, stable = splitReplicas(rows[1:]); !slices.Equal(stable, []string{"sick"}) {
		t.Errorf("stable = %v, want the unhealthy one when none is healthy", stable)
	}
}
