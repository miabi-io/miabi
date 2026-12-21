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

package marketplace

import (
	"errors"
	"slices"
	"testing"

	"github.com/miabi-io/miabi/internal/services/marketplace/manifest"
)

type fakeSecrets map[string]bool

func (f fakeSecrets) ExistsByName(_ uint, name string) bool { return f[name] }

func secretTemplate(t *testing.T) *manifest.Manifest {
	t.Helper()
	m, err := manifest.Parse([]byte(`
apiVersion: miabi.io/v1
kind: Template
metadata: {name: demo, displayName: Demo, version: 1.0.0}
inputs:
  - {key: smtp, type: secret, required: true}
  - {key: workers, type: bool, default: "true"}
applications:
  - name: web
    image: demo
    env: {SMTP: "{{ .inputs.smtp }}", KEY: "${{ secrets.API_KEY }}"}
  - name: worker
    image: demo
    when: {input: workers}
`))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestResolveInputsKeepsSecretName(t *testing.T) {
	m := secretTemplate(t)
	all, kept, err := resolveInputs(m, map[string]string{"smtp": "MAIL_PW"})
	if err != nil {
		t.Fatal(err)
	}
	if all["smtp"] != "MAIL_PW" || kept["smtp"] != "MAIL_PW" {
		t.Fatalf("all %v kept %v", all, kept)
	}
	if _, _, err := resolveInputs(m, map[string]string{"smtp": "not a name"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("got %v", err)
	}
}

func TestCheckSecrets(t *testing.T) {
	m := secretTemplate(t)
	s := &Service{secrets: fakeSecrets{"MAIL_PW": true}}
	err := s.checkSecrets(1, m, map[string]string{"smtp": "MAIL_PW"})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("missing API_KEY should fail, got %v", err)
	}
	s.secrets = fakeSecrets{"MAIL_PW": true, "API_KEY": true}
	if err := s.checkSecrets(1, m, map[string]string{"smtp": "MAIL_PW"}); err != nil {
		t.Fatal(err)
	}
}

func TestUpgradeInputs(t *testing.T) {
	m := secretTemplate(t)
	got := upgradeInputs(m, map[string]string{"smtp": "OLD"}, map[string]string{"smtp": " ", "extra": "x"})
	if got["smtp"] != "OLD" || got["workers"] != "true" || got["extra"] != "x" {
		t.Fatalf("got %v", got)
	}
	if a := m.Active(upgradeInputs(m, map[string]string{"workers": "false"}, nil)); len(a.Applications) != 1 {
		t.Fatalf("stored answer should disable the worker, got %d apps", len(a.Applications))
	}
}

func TestDisabledViews(t *testing.T) {
	m := secretTemplate(t)
	v := disabledViews(m, m.Active(map[string]string{"workers": "false"}))
	if len(v) != 1 || !v["worker"].Disabled {
		t.Fatalf("got %v", v)
	}
}

func TestStrategyOf(t *testing.T) {
	if strategyOf(manifest.AppSpec{}) != "rolling" || strategyOf(manifest.AppSpec{Strategy: "recreate"}) != "recreate" {
		t.Fatal("strategyOf")
	}
	_, err := manifest.Parse([]byte(`
apiVersion: miabi.io/v1
kind: Template
metadata: {name: demo, displayName: Demo, version: 1.0.0}
applications:
  - {name: web, image: demo, strategy: canary}
`))
	if err == nil {
		t.Fatal("canary should be rejected")
	}
}

func TestTemplateArgs(t *testing.T) {
	old, upd, mine := []string{"serve"}, []string{"serve", "--http"}, []string{"debug"}
	cases := []struct {
		name           string
		cur, was, want []string
		next           []string
		kept           bool
	}{
		{"unchanged template", mine, old, old, mine, false},
		{"follows template", old, old, upd, upd, false},
		{"already current", upd, old, upd, upd, false},
		{"console edit wins", mine, old, upd, mine, true},
		{"template clears it", old, old, nil, nil, false},
		{"template adds one", nil, nil, upd, upd, false},
		{"cleared entrypoint kept", []string{""}, nil, upd, []string{""}, true},
	}
	for _, c := range cases {
		next, kept := templateArgs(c.cur, c.was, c.want)
		if kept != c.kept || !slices.Equal(next, c.next) {
			t.Errorf("%s: got %v kept=%v, want %v kept=%v", c.name, next, kept, c.next, c.kept)
		}
	}
}
