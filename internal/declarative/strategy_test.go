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
	"github.com/miabi-io/miabi/internal/models"
)

func appYAML(strategy string) string {
	body := `
apiVersion: miabi.io/v1
kind: Application
metadata: { name: web }
spec:
  image: ghcr.io/org/web
  ports: [{ container: 8080 }]
`
	if strategy != "" {
		body += "  deployment:\n    strategy: " + strategy + "\n"
	}
	return body
}

func TestStrategyParses(t *testing.T) {
	for _, st := range []string{"recreate", "rolling", "canary"} {
		set, err := d.Parse([]byte(appYAML(st)))
		if err != nil {
			t.Fatalf("%s: %v", st, err)
		}
		r, _ := set.Get("Application/web")
		if r.Application.Strategy() != st {
			t.Errorf("strategy = %q, want %q", r.Application.Strategy(), st)
		}
	}
}

func TestUnknownStrategyIsRejected(t *testing.T) {
	_, err := d.Parse([]byte(appYAML("blue-green")))
	if err == nil || !strings.Contains(err.Error(), "recreate, rolling or canary") {
		t.Errorf("error = %v, want the accepted values named", err)
	}
}

// The package doesn't import the model's strategy constants; this catches drift between the lists.
func TestManifestStrategiesMatchTheModel(t *testing.T) {
	for _, st := range []models.DeployStrategy{models.DeployRecreate, models.DeployRolling, models.DeployCanary} {
		if _, err := d.Parse([]byte(appYAML(string(st)))); err != nil {
			t.Errorf("the model accepts %q but the manifest does not: %v", st, err)
		}
	}
}

// An omitted strategy must not diff against a console-configured one, or every apply resets it.
func TestOmittedStrategyIsNotDrift(t *testing.T) {
	desired, err := d.Parse([]byte(appYAML("")))
	if err != nil {
		t.Fatal(err)
	}
	actual, err := d.Parse([]byte(appYAML("canary")))
	if err != nil {
		t.Fatal(err)
	}
	if d.BuildPlan(desired, actual, d.PlanOptions{}).HasChanges() {
		t.Error("a manifest silent about strategy planned a change against a canary app")
	}
}

// ...but a manifest that does state one has to converge it.
func TestDeclaredStrategyConverges(t *testing.T) {
	desired, err := d.Parse([]byte(appYAML("canary")))
	if err != nil {
		t.Fatal(err)
	}
	actual, err := d.Parse([]byte(appYAML("rolling")))
	if err != nil {
		t.Fatal(err)
	}
	plan := d.BuildPlan(desired, actual, d.PlanOptions{})
	for _, c := range plan.Changes {
		for _, f := range c.Fields {
			if f.Field == "deployment.strategy" && f.From == "rolling" && f.To == "canary" {
				return
			}
		}
	}
	t.Errorf("a strategy change did not plan: %+v", plan.Changes)
}

// An exported git-source app must re-apply as the same app, not an image pull of its last build.
func TestSourceBlockParses(t *testing.T) {
	set, err := d.Parse([]byte(`
apiVersion: miabi.io/v1
kind: Application
metadata: { name: web }
spec:
  source:
    git: https://github.com/acme/web
    ref: main
    buildMethod: buildpack
    builder: paketobuildpacks/builder-jammy-base
    buildEnv: { BP_GO_VERSION: "1.26" }
  ports: [{ container: 8080 }]
`))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := set.Get("Application/web")
	src := r.Application.Source
	if src == nil || src.Git != "https://github.com/acme/web" || src.Ref != "main" {
		t.Fatalf("source = %+v", src)
	}
	if src.BuildMethod() != "buildpack" || src.BuildpackEnv()["BP_GO_VERSION"] != "1.26" || src.Builder() != "paketobuildpacks/builder-jammy-base" {
		t.Errorf("old flat spelling not adopted into source.build: %+v", src.Build)
	}
	if src.DeprecatedBuildMethod != "" || src.DeprecatedBuildEnv != nil {
		t.Errorf("deprecated fields kept after adoption: %+v", src)
	}
	plan := d.BuildPlan(set, d.NewResourceSet(), d.PlanOptions{})
	if len(plan.Warnings) == 0 || !strings.Contains(plan.Warnings[0], "deprecated") {
		t.Errorf("warnings = %v, want the old spelling flagged", plan.Warnings)
	}
}

func TestSourceBuildBlockParses(t *testing.T) {
	set, err := d.Parse([]byte(`
apiVersion: miabi.io/v1
kind: Application
metadata: { name: web }
spec:
  source:
    repository: guestbook
    ref: main
    path: services/web
    build:
      method: dockerfile
      dockerfile:
        file: deploy/Dockerfile
        target: runtime
        args: { GO_VERSION: "1.26", NPM_TOKEN: "${{ secrets.npm-token }}" }
  ports: [{ container: 8080 }]
`))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := set.Get("Application/web")
	src := r.Application.Source
	if src.Repository != "guestbook" || src.Path != "services/web" || src.DockerfileFile() != "deploy/Dockerfile" ||
		src.BuildTarget() != "runtime" || src.BuildArgs()["GO_VERSION"] != "1.26" {
		t.Errorf("source = %+v / %+v", src, src.Build)
	}
	if plan := d.BuildPlan(set, d.NewResourceSet(), d.PlanOptions{}); len(plan.Warnings) != 0 {
		t.Errorf("the current spelling warned: %v", plan.Warnings)
	}
}

func TestSourceAndImageAreMutuallyExclusive(t *testing.T) {
	_, err := d.Parse([]byte(`
apiVersion: miabi.io/v1
kind: Application
metadata: { name: web }
spec:
  image: nginx
  source: { git: https://github.com/acme/web }
`))
	if err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Errorf("error = %v, want the conflict named", err)
	}
}

func TestApplicationNeedsImageOrSource(t *testing.T) {
	_, err := d.Parse([]byte(`
apiVersion: miabi.io/v1
kind: Application
metadata: { name: web }
spec: { tag: "1.0" }
`))
	if err == nil || !strings.Contains(err.Error(), "one of image or source") {
		t.Errorf("error = %v", err)
	}
}

func TestSourceValidation(t *testing.T) {
	cases := []struct{ name, spec, want string }{
		{"git or repository required", "source: { ref: main }", "source.git or source.repository is required"},
		{"bad build method", "source: { git: https://x/y, build: { method: kaniko } }", "auto, dockerfile or buildpack"},
		{"bad old build method", "source: { git: https://x/y, buildMethod: kaniko }", "auto, dockerfile or buildpack"},
		{"buildpack settings on a dockerfile build", "source: { git: https://x/y, build: { method: dockerfile, buildpack: { builder: paketo } } }", "not method: dockerfile"},
		{"old buildpack settings on a dockerfile build", "source: { git: https://x/y, buildMethod: dockerfile, builder: paketo }", "not method: dockerfile"},
		{"dockerfile settings on a buildpack build", "source: { git: https://x/y, build: { method: buildpack, dockerfile: { target: x } } }", "not method: buildpack"},
		{"both spellings", "source: { git: https://x/y, buildMethod: dockerfile, build: { method: buildpack } }", "old spelling of source.build.method"},
		{"absolute path", "source: { git: https://x/y, path: /etc }", "relative to the repository root"},
		{"escaping path", "source: { git: https://x/y, path: a/../../b }", "stay inside the repository"},
		{"escaping dockerfile", "source: { git: https://x/y, build: { dockerfile: { file: ../Dockerfile } } }", "stay inside the repository"},
		{"bad arg name", "source: { git: https://x/y, build: { dockerfile: { args: { 1A: x } } } }", "not a valid Dockerfile ARG"},
		{"bad target", "source: { git: https://x/y, build: { dockerfile: { target: 'a b' } } }", "not a valid stage name"},
		{"secret in buildpack env", "source: { git: https://x/y, build: { buildpack: { env: { T: '${{ secrets.t }}' } } } }", "references a secret"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := d.Parse([]byte("apiVersion: miabi.io/v1\nkind: Application\nmetadata: { name: web }\nspec:\n  " + tc.spec + "\n"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestSourceChangesConverge(t *testing.T) {
	mk := func(ref string) *d.ResourceSet {
		set, err := d.Parse([]byte(`
apiVersion: miabi.io/v1
kind: Application
metadata: { name: web }
spec:
  source: { git: https://github.com/acme/web, ref: ` + ref + ` }
  ports: [{ container: 8080 }]
`))
		if err != nil {
			t.Fatal(err)
		}
		return set
	}
	if !d.BuildPlan(mk("next"), mk("main"), d.PlanOptions{}).HasChanges() {
		t.Error("changing the built ref did not plan a change")
	}
	if d.BuildPlan(mk("main"), mk("main"), d.PlanOptions{}).HasChanges() {
		t.Error("an unchanged source planned a change")
	}
}

func TestSourceGitAndRepositoryCompareOnlyWhenStated(t *testing.T) {
	parse := func(src string) *d.ResourceSet {
		set, err := d.Parse([]byte("apiVersion: miabi.io/v1\nkind: Application\nmetadata: { name: web }\nspec:\n  source: " + src + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		return set
	}
	live := parse("{ git: https://github.com/acme/web.git, repository: acme-web, ref: main }")
	for _, desired := range []string{
		"{ git: https://GitHub.com/acme/web, ref: main }",
		"{ repository: acme-web, ref: main }",
	} {
		if plan := d.BuildPlan(parse(desired), live, d.PlanOptions{}); plan.HasChanges() {
			t.Errorf("%s planned %+v against the live app", desired, plan.Changes)
		}
	}
	if !d.BuildPlan(parse("{ repository: other, ref: main }"), live, d.PlanOptions{}).HasChanges() {
		t.Error("pointing the app at another repository did not plan a change")
	}
}

// The package doesn't import the model's build-method constants; this catches drift between the lists.
func TestManifestBuildMethodsMatchTheModel(t *testing.T) {
	for _, m := range []models.AppBuildMethod{models.BuildAuto, models.BuildDockerfile, models.BuildBuildpack} {
		y := "apiVersion: miabi.io/v1\nkind: Application\nmetadata: { name: web }\nspec:\n  source: { git: https://x/y, build: { method: " + string(m) + " } }\n"
		if _, err := d.Parse([]byte(y)); err != nil {
			t.Errorf("the model accepts %q but the manifest does not: %v", m, err)
		}
	}
}
