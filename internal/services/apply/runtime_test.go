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

package apply

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/declarative"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/application"
	"github.com/miabi-io/miabi/internal/services/placement"
)

func roundTripFields(t *testing.T, app *models.Application, wants ...string) []declarative.FieldDiff {
	t.Helper()
	live := appResource(app, nil, nil, nil, nil, nil)
	b, err := declarative.Marshal(setOf(live))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range wants {
		if !strings.Contains(string(b), want) {
			t.Errorf("bundle is missing %q:\n%s", want, b)
		}
	}
	desired, err := declarative.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	var fields []declarative.FieldDiff
	for _, ch := range declarative.BuildPlan(desired, setOf(live), declarative.PlanOptions{}).Changes {
		fields = append(fields, ch.Fields...)
	}
	return fields
}

// An exported service must apply as itself: re-applying the bundle leaves its replicas and constraints alone.
func TestServiceAppRoundTrips(t *testing.T) {
	app := &models.Application{
		Name: "web", SourceType: models.AppSourceImage, Image: "nginx", Tag: "1.27",
		RuntimeKind: models.RuntimeService, Replicas: 3, PlacementConstraints: []string{"node.labels.disk==ssd"},
		UpdateConfig: &models.ServiceUpdateConfig{Parallelism: 1, DelaySeconds: 10},
	}
	for _, f := range roundTripFields(t, app, "runtime: service", "replicas: 3", "node.labels.disk==ssd", "delaySeconds: 10") {
		if strings.HasPrefix(f.Field, "deployment.") || strings.HasPrefix(f.Field, "placement.") {
			t.Errorf("round trip drifted on %s: %q → %q", f.Field, f.From, f.To)
		}
	}
}

func TestReplicasTurnAContainerIntoAService(t *testing.T) {
	live := appResource(&models.Application{Name: "web", SourceType: models.AppSourceImage, Image: "nginx", Replicas: 1}, nil, nil, nil, nil, nil)
	desired, err := declarative.Parse([]byte(webApp + "  deployment:\n    replicas: 3\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{"deployment.runtime": {"container", "service"}, "deployment.replicas": {"", "3"}}
	for _, ch := range declarative.BuildPlan(desired, setOf(live), declarative.PlanOptions{}).Changes {
		for _, f := range ch.Fields {
			if w, ok := want[f.Field]; ok {
				if f.From != w[0] || f.To != w[1] {
					t.Errorf("%s: %q → %q, want %q → %q", f.Field, f.From, f.To, w[0], w[1])
				}
				delete(want, f.Field)
			}
		}
	}
	if len(want) > 0 {
		t.Errorf("plan is missing %v", want)
	}
}

func TestOneReplicaKeepsAService(t *testing.T) {
	live := appResource(&models.Application{Name: "web", SourceType: models.AppSourceImage, Image: "nginx",
		RuntimeKind: models.RuntimeService, Replicas: 3}, nil, nil, nil, nil, nil)
	desired, err := declarative.Parse([]byte(webApp + "  deployment:\n    replicas: 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range declarative.BuildPlan(desired, setOf(live), declarative.PlanOptions{}).Changes {
		for _, f := range ch.Fields {
			if f.Field == "deployment.runtime" {
				t.Errorf("scaling to one replica changed the runtime: %q → %q", f.From, f.To)
			}
		}
	}
}

func TestExportStatesTheServiceRuntime(t *testing.T) {
	spec := appResource(&models.Application{Name: "web", Image: "nginx", RuntimeKind: models.RuntimeService, Replicas: 3}, nil, nil, nil, nil, nil).Application
	trimDefaults(spec, "eu")
	if spec.Deployment == nil || spec.Deployment.Runtime != "service" {
		t.Errorf("deployment = %+v, want runtime: service stated", spec.Deployment)
	}
}

func TestImpliedServiceErrNamesTheSetting(t *testing.T) {
	implied := &declarative.ApplicationSpec{Deployment: &declarative.DeploymentSpec{Replicas: 3}}
	if err := impliedServiceErr(implied, application.ErrClusterDisabled); !errors.Is(err, application.ErrClusterDisabled) ||
		!strings.Contains(err.Error(), "deployment.replicas: 3 runs the app as a service") {
		t.Errorf("err = %v", err)
	}
	stated := &declarative.ApplicationSpec{Deployment: &declarative.DeploymentSpec{Runtime: "service", Replicas: 3}}
	if err := impliedServiceErr(stated, application.ErrClusterDisabled); err != application.ErrClusterDisabled {
		t.Errorf("a stated runtime was annotated: %v", err)
	}
}

func TestSecurityRoundTrips(t *testing.T) {
	app := &models.Application{
		Name: "web", SourceType: models.AppSourceImage, Image: "nginx", RunAsUser: "1000:1000",
		ReadOnlyRootFilesystem: true, NoNewPrivileges: true,
		AddCapabilities: []string{"NET_BIND_SERVICE"}, DropCapabilities: []string{"ALL"},
	}
	fields := roundTripFields(t, app, "runAsUser: 1000:1000", "readOnlyRootFilesystem: true", "noNewPrivileges: true", "- ALL")
	for _, f := range fields {
		if strings.HasPrefix(f.Field, "security.") {
			t.Errorf("round trip drifted on %s: %q → %q", f.Field, f.From, f.To)
		}
	}
	if sec := securitySpecOf(&models.Application{}); sec != nil {
		t.Errorf("an app on the defaults exported a security block: %+v", sec)
	}
}

func TestLiveAppStatesItsDefaults(t *testing.T) {
	spec := appResource(&models.Application{Name: "web", Image: "nginx", Replicas: 1}, nil, nil, nil, nil, nil).Application
	if spec.Runtime() != "container" || spec.Strategy() != "rolling" || spec.Replicas() != 0 || spec.Constraints() != nil || spec.Update() != nil {
		t.Errorf("deployment = %+v, placement = %+v", spec.Deployment, spec.Placement)
	}
}

func TestExportTrimsDefaults(t *testing.T) {
	spec := appResource(&models.Application{Name: "web", Image: "nginx"}, nil, nil, nil, nil, nil).Application
	spec.Placement = &declarative.ApplicationPlacementSpec{Location: "eu"}
	trimDefaults(spec, "eu")
	if spec.Placement != nil || spec.Deployment != nil {
		t.Errorf("placement = %+v, deployment = %+v, want both trimmed away", spec.Placement, spec.Deployment)
	}
	canary := appResource(&models.Application{Name: "web", Image: "nginx", DeployStrategy: models.DeployCanary}, nil, nil, nil, nil, nil).Application
	trimDefaults(canary, "eu")
	if canary.Strategy() != "canary" || canary.Runtime() != "" {
		t.Errorf("deployment = %+v, want canary kept and the container runtime trimmed", canary.Deployment)
	}
}

func TestSharedCluster(t *testing.T) {
	nodes := map[string]appPlacement{"pg": {cluster: 2}, "cache": {cluster: 2}, "legacy": {cluster: 1}}
	for _, tc := range []struct {
		refs []string
		want uint
	}{
		{[]string{"pg", "cache"}, 2},
		{[]string{"pg", "unknown"}, 2},
		{[]string{"pg", "legacy"}, 0},
		{[]string{"unknown"}, 0},
	} {
		refs := map[string]bool{}
		for _, r := range tc.refs {
			refs[r] = true
		}
		if got := sharedCluster(refs, nodes); got != tc.want {
			t.Errorf("sharedCluster(%v) = %d, want %d", tc.refs, got, tc.want)
		}
	}
}

type fakePlacer struct{ clusters map[string]*models.Cluster }

func (fakePlacer) Place(placement.Request) (placement.Result, error) { return placement.Result{}, nil }
func (fakePlacer) LocationName(uint) string                          { return "" }

func (p fakePlacer) ResolveLocation(_ uint, location string, admin bool) (*models.Cluster, error) {
	c, ok := p.clusters[location]
	switch {
	case !ok:
		return nil, placement.ErrLocationNotFound
	case c.Visibility == models.ClusterVisibilityRestricted && !admin:
		return nil, placement.ErrLocationNotFound
	}
	return c, nil
}

type fakeCap struct{ swarm map[uint]bool }

func (c fakeCap) IsSwarm(id uint) bool       { return c.swarm[id] }
func (fakeCap) ClusterOfServer(uint) uint    { return 1 }
func (fakeCap) LocationLabel(id uint) string { return "" }

func planLocations(t *testing.T, manifest string, admin bool) error {
	t.Helper()
	s := &Service{
		placer: fakePlacer{clusters: map[string]*models.Cluster{
			"eu":  {ID: 1, Name: "eu"},
			"us":  {ID: 2, Name: "us"},
			"gpu": {ID: 3, Name: "gpu", Visibility: models.ClusterVisibilityRestricted},
		}},
		cluster: fakeCap{swarm: map[uint]bool{1: true}},
	}
	desired, err := declarative.Parse([]byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	plan := declarative.BuildPlan(desired, declarative.NewResourceSet(), declarative.PlanOptions{})
	return s.checkLocations(7, plan, desired, admin)
}

const webApp = "apiVersion: miabi.io/v1\nkind: Application\nmetadata:\n  name: web\nspec:\n  image: nginx\n"

func located(location string) string { return "  placement:\n    location: " + location + "\n" }

const asService = "  deployment:\n    runtime: service\n"

const mountsData = "  mounts:\n    - volume: data\n      path: /data\n"

func dataVolume(location string) string {
	v := "apiVersion: miabi.io/v1\nkind: Volume\nmetadata:\n  name: data\nspec:\n  size: 1Gi\n"
	if location != "" {
		v += located(location)
	}
	return v + "---\n"
}

func TestPlanRefusesAnUnusableLocation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		manifest string
		admin    bool
		want     string
	}{
		{"unknown", webApp + located("mars"), false, `location "mars"`},
		{"restricted reads as unknown", webApp + located("gpu"), false, "no such location"},
		{"service off swarm", webApp + located("us") + asService, false, "runs no swarm"},
		{"implied service off swarm", webApp + located("us") + "  deployment:\n    replicas: 3\n", false, "deployment.replicas: 3 runs it as a service"},
		{"stack elsewhere", "apiVersion: miabi.io/v1\nkind: Stack\nmetadata:\n  name: shop\nspec:\n" + located("eu") + "---\n" +
			webApp + "  stack: shop\n" + located("us"), false, `its stack "shop" is in "eu"`},
		{"volume elsewhere", dataVolume("us") + webApp + located("eu") + mountsData, false, `mounts volume "data" in "us"`},
		{"volume elsewhere than the stack", "apiVersion: miabi.io/v1\nkind: Stack\nmetadata:\n  name: shop\nspec:\n" + located("eu") + "---\n" +
			dataVolume("us") + webApp + "  stack: shop\n" + mountsData, false, `mounts volume "data" in "us"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := planLocations(t, tc.manifest, tc.admin)
			if !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want an invalid manifest mentioning %q", err, tc.want)
			}
		})
	}
}

func TestPlanAcceptsUsableLocations(t *testing.T) {
	for _, tc := range []struct {
		name     string
		manifest string
		admin    bool
	}{
		{"unstated", webApp, false},
		{"service on swarm", webApp + located("eu") + asService, false},
		{"implied service on swarm", webApp + located("eu") + "  deployment:\n    replicas: 3\n", false},
		{"one replica off swarm", webApp + located("us") + "  deployment:\n    replicas: 1\n", false},
		{"restricted for an admin", webApp + located("gpu"), true},
		{"volume in the app's location", dataVolume("eu") + webApp + located("eu") + mountsData, false},
		{"volume location unstated", dataVolume("") + webApp + located("eu") + mountsData, false},
		{"app location unstated", dataVolume("us") + webApp + mountsData, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := planLocations(t, tc.manifest, tc.admin); err != nil {
				t.Errorf("err = %v", err)
			}
		})
	}
}

type recordingPlacer struct {
	fakePlacer
	got *placement.Request
}

func (p recordingPlacer) Place(req placement.Request) (placement.Result, error) {
	*p.got = req
	return placement.Result{}, nil
}

func TestVolumeFollowsTheAppMountingIt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		manifest string
		want     string
	}{
		{"app location", dataVolume("") + webApp + located("eu") + mountsData, "eu"},
		{"stack location", "apiVersion: miabi.io/v1\nkind: Stack\nmetadata:\n  name: shop\nspec:\n" + located("us") + "---\n" +
			dataVolume("") + webApp + "  stack: shop\n" + mountsData, "us"},
		{"own location", dataVolume("eu") + webApp + mountsData, "eu"},
		{"no app", strings.TrimSuffix(dataVolume(""), "---\n"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got placement.Request
			s := &Service{placer: recordingPlacer{got: &got}}
			desired, err := declarative.Parse([]byte(tc.manifest))
			if err != nil {
				t.Fatal(err)
			}
			vol, _ := desired.Get(string(declarative.KindVolume) + "/data")
			ch := declarative.Change{Kind: declarative.KindVolume, Name: "data", Action: declarative.ActionCreate}
			if _, err := s.placeVolume(context.Background(), 7, ch, vol.Volume, desired); err != nil {
				t.Fatal(err)
			}
			if got.Location != tc.want {
				t.Errorf("placed in %q, want %q", got.Location, tc.want)
			}
		})
	}
}

func TestPlanRefusesAMove(t *testing.T) {
	s := &Service{placer: fakePlacer{clusters: map[string]*models.Cluster{"eu": {ID: 1, Name: "eu"}, "us": {ID: 2, Name: "us"}}}}
	parse := func(m string) *declarative.ResourceSet {
		set, err := declarative.Parse([]byte(m))
		if err != nil {
			t.Fatal(err)
		}
		return set
	}
	desired := parse(strings.TrimSuffix(dataVolume("eu"), "---\n"))
	actual := parse(strings.TrimSuffix(dataVolume("us"), "---\n"))
	plan := declarative.BuildPlan(desired, actual, declarative.PlanOptions{})
	err := s.checkLocations(7, plan, desired, false)
	if !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), "moving it") {
		t.Fatalf("err = %v, want the move refused", err)
	}
}

// A replicated service cannot mount a volume created from the manifest: it exists on one node only.
func TestPlanRefusesAReplicatedServiceOnNodeLocalStorage(t *testing.T) {
	replicated := "  deployment:\n    runtime: service\n    replicas: 3\n"
	err := planLocations(t, dataVolume("eu")+webApp+located("eu")+replicated+mountsData, false)
	if !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), "node-local volume") {
		t.Fatalf("err = %v, want the replicated mount refused", err)
	}
	single := "  deployment:\n    runtime: service\n    replicas: 1\n"
	if err := planLocations(t, dataVolume("eu")+webApp+located("eu")+single+mountsData, false); err != nil {
		t.Fatalf("one replica: %v", err)
	}
}
