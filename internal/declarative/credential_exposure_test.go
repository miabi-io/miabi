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
	"fmt"
	"strings"
	"testing"

	d "github.com/miabi-io/miabi/internal/declarative"
)

const canary = "sk_live_CANARY"

func canaryContext() d.RenderContext {
	return d.RenderContext{
		Secrets: map[string]string{"KEY": canary},
		Databases: map[string]d.ConnView{"maindb": {
			Host: "db", User: "app", Password: canary, URI: "postgres://app:" + canary + "@db/app",
		}},
	}
}

func planFields(kind d.Kind, env map[string]string) map[string]string {
	r := d.NewRenderer(canaryContext())
	rendered := r.RenderEnvLenient("web", env)
	resource := func(env map[string]string, secret []string) d.Resource {
		res := d.Resource{Kind: kind, Metadata: d.Meta{Name: "web"}}
		switch kind {
		case d.KindApplication:
			res.Application = &d.ApplicationSpec{Image: "nginx", Env: env, SecretEnv: secret}
		case d.KindStack:
			res.Stack = &d.StackSpec{Env: env, SecretEnv: secret}
		case d.KindCronJob:
			res.CronJob = &d.CronJobSpec{}
			res.CronJob.Env, res.CronJob.SecretEnv = env, secret
		}
		return res
	}
	desired, actual := d.NewResourceSet(), d.NewResourceSet()
	desired.Add(resource(rendered, r.CredentialKeys()))
	actual.Add(resource(nil, nil))
	out := map[string]string{}
	for _, c := range d.BuildPlan(desired, actual, d.PlanOptions{}).Changes {
		for _, f := range c.Fields {
			out[strings.TrimPrefix(f.Field, "env.")] = f.To
		}
	}
	return out
}

func TestPlanNeverShowsACredential(t *testing.T) {
	env := map[string]string{
		"PLAIN": "{{ .secrets.KEY }}-x", "PIPED": "{{ .secrets.KEY | upper | lower }}",
		"RANGE": "{{ range $k, $v := .secrets }}{{ $k }}={{ $v }};{{ end }}",
		"INDEX": `{{ index .secrets "KEY" }}`, "WITH": "{{ with .secrets }}{{ .KEY }}{{ end }}",
		"PRINT": `{{ printf "%v" .secrets }}`, "DOT": "{{ . }}", "ROOT": "{{ $ }}", "JSON": "{{ html . }}",
		"DB": "{{ range .databases }}{{ .uri }}{{ end }}", "DBINDEX": `{{ index .databases "maindb" "password" }}`,
		"URI": "x{{ .databases.maindb.uri }}", "DBPIPED": "{{ .databases.maindb.password | base64 }}",
		"SLICE": "{{ slice .secrets.KEY 0 3 }}", "LEN": "{{ len .secrets.KEY }}",
	}
	for _, kind := range []d.Kind{d.KindApplication, d.KindStack, d.KindCronJob} {
		got := planFields(kind, env)
		if len(got) < len(env) {
			t.Fatalf("%s: plan lists %d env fields, want at least %d: %v", kind, len(got), len(env), got)
		}
		for _, k := range []string{"PIPED", "SLICE", "LEN", "DBPIPED"} {
			if got[k] != "(secret)" {
				t.Errorf("%s: %s = %q, want it masked", kind, k, got[k])
			}
		}
		for k, v := range got {
			if strings.Contains(strings.ToLower(v), "canary") {
				t.Errorf("%s: %s leaks a credential: %q", kind, k, v)
			}
		}
	}
}

// A template that fails only for the right guess must look the same as one that renders.
func TestPlanIsNoOracleForAGuessedSecret(t *testing.T) {
	for _, cond := range []string{
		`eq .secrets.KEY %q`, `eq (slice .secrets.KEY 0 14) %q`, `eq .databases.maindb.password %q`,
	} {
		tmpl := "{{ if " + cond + " }}{{ .inputs.nope }}{{ end }}"
		got := planFields(d.KindApplication, map[string]string{
			"RIGHT": fmt.Sprintf(tmpl, canary), "WRONG": fmt.Sprintf(tmpl, "sk_live_WRONG1"),
		})
		if got["RIGHT"] != "(secret)" || got["WRONG"] != "(secret)" {
			t.Errorf("%s: right guess %q, wrong guess %q; want both masked", cond, got["RIGHT"], got["WRONG"])
		}
	}
}

func TestBareCollectionIsRefusedWithAHint(t *testing.T) {
	r := d.NewRenderer(canaryContext())
	for _, s := range []string{`{{ index .secrets "KEY" }}`, "{{ range .databases }}{{ .uri }}{{ end }}"} {
		if out, err := r.RenderString("t", s); err == nil || !strings.Contains(err.Error(), "by name") {
			t.Errorf("%s = %q, %v; want an error naming the supported form", s, out, err)
		}
	}
	if _, err := r.RenderFiles("c", map[string]string{"f": "<< range .secrets >><< . >><< end >>"}, []string{"<<", ">>"}); err == nil {
		t.Error("a config file with custom delimiters could range over the vault")
	}
}

func TestUnknownFingerprintsAreNotDrift(t *testing.T) {
	live, want := d.NewResourceSet(), d.NewResourceSet()
	live.Add(d.Resource{Kind: d.KindConfig, Metadata: d.Meta{Name: "c"}, Config: &d.ConfigSpec{Sensitive: true, DigestFP: "abc"}})
	want.Add(d.Resource{Kind: d.KindConfig, Metadata: d.Meta{Name: "c"}, Config: &d.ConfigSpec{Sensitive: true, DigestUnknown: true}})
	live.Add(d.Resource{Kind: d.KindJob, Metadata: d.Meta{Name: "j"}, Job: &d.JobSpec{SpecFP: "abc"}})
	want.Add(d.Resource{Kind: d.KindJob, Metadata: d.Meta{Name: "j"}, Job: &d.JobSpec{SpecUnknown: true}})
	if p := d.BuildPlan(want, live, d.PlanOptions{}); len(p.Changes) != 0 {
		t.Errorf("unknown fingerprints read as drift: %+v", p.Changes)
	}
}
