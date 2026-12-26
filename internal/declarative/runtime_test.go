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

package declarative_test

import (
	"strings"
	"testing"

	d "github.com/miabi-io/miabi/internal/declarative"
)

func appManifest(spec string) []byte {
	return []byte("apiVersion: miabi.io/v1\nkind: Application\nmetadata:\n  name: web\nspec:\n  image: nginx\n" + spec)
}

func TestServiceRuntimeParses(t *testing.T) {
	set, err := d.Parse(appManifest("  placement:\n    location: eu\n    constraints: [\"node.labels.disk==ssd\"]\n" +
		"  deployment:\n    runtime: service\n    replicas: 3\n    update:\n      parallelism: 1\n      delaySeconds: 10\n"))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := set.Get("Application/web")
	a := r.Application
	if a.Runtime() != "service" || a.Replicas() != 3 || len(a.Constraints()) != 1 || a.Location() != "eu" ||
		a.Update() == nil || a.Update().DelaySeconds != 10 {
		t.Errorf("spec = %+v", a)
	}
}

func TestRuntimeValidation(t *testing.T) {
	for _, tc := range []struct{ name, spec, want string }{
		{"unknown runtime", "  deployment:\n    runtime: vm\n", "must be container or service"},
		{"constraints on a container", "  deployment:\n    runtime: container\n  placement:\n    constraints: [\"node.role==worker\"]\n", "placement.constraints applies to an app with several replicas"},
		{"too many replicas", "  deployment:\n    runtime: service\n    replicas: 101\n", "between 1 and 100"},
		{"malformed constraint", "  deployment:\n    runtime: service\n  placement:\n    constraints: [\"node.role worker\"]\n", "must read"},
		{"negative delay", "  deployment:\n    runtime: service\n    update:\n      delaySeconds: -1\n", "cannot be negative"},
		{"devices on a service", "  deployment:\n    runtime: service\n  security:\n    devices: [/dev/net/tun]\n", "replicated service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := d.Parse(appManifest(tc.spec))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestServiceIsOnlyChosenExplicitly(t *testing.T) {
	for _, tc := range []struct{ name, spec, runtime, needs string }{
		{"replicas above 1", "  deployment:\n    replicas: 3\n", "", ""},
		{"replicas on a stated container", "  deployment:\n    runtime: container\n    replicas: 3\n", "container", ""},
		{"update with replicas", "  deployment:\n    replicas: 2\n    update:\n      parallelism: 1\n", "", ""},
		{"update alone", "  deployment:\n    update:\n      parallelism: 1\n", "", "deployment.update"},
		{"constraints alone", "  placement:\n    constraints: [\"node.role==worker\"]\n", "", "placement.constraints"},
		{"cleared constraints", "  placement:\n    constraints: []\n", "", ""},
		{"devices with replicas", "  deployment:\n    replicas: 2\n  security:\n    devices: [/dev/net/tun]\n", "", ""},
		{"stated service", "  deployment:\n    runtime: service\n  placement:\n    constraints: [\"node.role==worker\"]\n", "service", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set, err := d.Parse(appManifest(tc.spec))
			if err != nil {
				t.Fatal(err)
			}
			r, _ := set.Get("Application/web")
			if got := r.Application.Runtime(); got != tc.runtime {
				t.Errorf("Runtime() = %q, want %q", got, tc.runtime)
			}
			if got := r.Application.NeedsReplicas(); got != tc.needs {
				t.Errorf("NeedsReplicas() = %q, want %q", got, tc.needs)
			}
		})
	}
}

func appSet(spec d.ApplicationSpec) *d.ResourceSet {
	spec.Image = "nginx"
	set := d.NewResourceSet()
	set.Add(d.Resource{APIVersion: d.APIVersion, Kind: d.KindApplication, Metadata: d.Meta{Name: "web"}, Application: &spec})
	return set
}

func appFields(desired, actual d.ApplicationSpec) []d.FieldDiff {
	for _, c := range d.BuildPlan(appSet(desired), appSet(actual), d.PlanOptions{}).Changes {
		if c.Kind == d.KindApplication && c.Name == "web" {
			return c.Fields
		}
	}
	return nil
}

// A service scaled in the console must not be scaled back by a manifest that never mentioned replicas.
func TestUnstatedServiceSettingsAreNotDrift(t *testing.T) {
	live := d.ApplicationSpec{
		Deployment: &d.DeploymentSpec{Runtime: "service", Replicas: 4, Update: &d.UpdateSpec{Parallelism: 2}},
		Placement:  &d.ApplicationPlacementSpec{Constraints: []string{"node.role==worker"}},
	}
	if fields := appFields(d.ApplicationSpec{}, live); len(fields) != 0 {
		t.Errorf("fields = %+v, want no drift", fields)
	}
	if fields := appFields(d.ApplicationSpec{Deployment: &d.DeploymentSpec{Runtime: "service"}}, live); len(fields) != 0 {
		t.Errorf("fields = %+v, want no drift", fields)
	}
}

func TestStatedServiceSettingsConverge(t *testing.T) {
	live := d.ApplicationSpec{
		Deployment: &d.DeploymentSpec{Runtime: "service", Replicas: 4},
		Placement:  &d.ApplicationPlacementSpec{Constraints: []string{"node.role==worker"}},
	}
	desired := d.ApplicationSpec{
		Deployment: &d.DeploymentSpec{Runtime: "service", Replicas: 2},
		Placement:  &d.ApplicationPlacementSpec{Constraints: []string{}},
	}
	got := map[string]d.FieldDiff{}
	fields := appFields(desired, live)
	for _, f := range fields {
		got[f.Field] = f
	}
	if len(fields) != 2 || got["deployment.replicas"].To != "2" ||
		got["placement.constraints"].From != "node.role==worker" || got["placement.constraints"].To != "" {
		t.Errorf("fields = %+v, want replicas 4 → 2 and constraints cleared", fields)
	}
	fields = appFields(d.ApplicationSpec{Deployment: &d.DeploymentSpec{Runtime: "container"}}, live)
	if len(fields) != 1 || fields[0].Field != "deployment.runtime" {
		t.Errorf("fields = %+v, want the runtime change alone", fields)
	}
}

func TestPlanNamesTheDefaultRuntimeOfANewReplicatedApp(t *testing.T) {
	spec := func(runtime string, replicas int) d.ApplicationSpec {
		return d.ApplicationSpec{Image: "nginx", Deployment: &d.DeploymentSpec{Runtime: runtime, Replicas: replicas}}
	}
	none := d.NewResourceSet()
	for name, tc := range map[string]struct {
		desired d.ApplicationSpec
		actual  *d.ResourceSet
		want    bool
	}{
		"new app, replicas":        {spec("", 3), none, true},
		"new app, one replica":     {spec("", 1), none, false},
		"new app, stated service":  {spec("service", 3), none, false},
		"existing service, scaled": {spec("", 3), appSet(spec("service", 2)), false},
	} {
		t.Run(name, func(t *testing.T) {
			got := false
			for _, ch := range d.BuildPlan(appSet(tc.desired), tc.actual, d.PlanOptions{IncludeNoop: true}).Changes {
				got = got || strings.Contains(ch.Reason, "runtime: container (default), 3 replicas")
			}
			if got != tc.want {
				t.Errorf("default runtime named = %v, want %v", got, tc.want)
			}
		})
	}
}
