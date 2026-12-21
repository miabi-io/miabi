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

package manifest

import (
	"slices"
	"strings"
	"testing"
)

const optionalWorkerYAML = `
apiVersion: miabi.io/v1
kind: Template
metadata: {name: posta, displayName: Posta, version: 1.0.0}
inputs:
  - {key: worker_mode, type: select, options: [dedicated, embedded], default: dedicated}
  - {key: smtp, type: secret, default: SMTP_PASSWORD}
databases:
  - {name: db, engine: postgres}
  - {name: queue, engine: redis}
volumes:
  - {name: data}
  - {name: spool}
configs:
  - name: app
    files:
      config.yaml: |
        db: {{ .databases.db.host }}
        jwt: ${{ env.JWT }}
        smtp: ${{ secrets.SMTP_PASSWORD }}
  - name: worker
    files:
      worker.yaml: "queue: {{ .databases.queue.uri }}"
stack:
  env:
    JWT: "{{ .inputs.worker_mode }}"
applications:
  - name: server
    image: posta
    env:
      SMTP: "{{ .inputs.smtp }}"
      WORKER: '{{ if eq .applications.worker.enabled "true" }}{{ .applications.worker.alias }}{{ end }}'
    mounts:
      - {config: app, path: /etc/app}
      - {volume: data, path: /data}
  - name: worker
    image: posta
    when: {input: worker_mode, equals: dedicated}
    ports:
      - {container: 9000, scheme: http}
    mounts:
      - {config: worker, path: /etc/worker}
      - {volume: spool, path: /spool}
routes:
  - {app: worker, host: "{{ .inputs.worker_mode }}.example.com"}
`

func TestRenderKeepsReferences(t *testing.T) {
	r := NewRenderer(Context{Inputs: map[string]string{"name": "x"}})
	got, err := r.RenderString("env", `{{ .inputs.name }}-${{ secrets.TOKEN }}-${{env.HOME}}`)
	if err != nil {
		t.Fatal(err)
	}
	if got != "x-${{ secrets.TOKEN }}-${{env.HOME}}" {
		t.Fatalf("got %q", got)
	}
	files, err := r.RenderFiles("c", map[string]string{"a": "pw: ${{ secrets.DB }}\nname: [[ .inputs.name ]]"}, []string{"[[", "]]"})
	if err != nil {
		t.Fatal(err)
	}
	if files["a"] != "pw: ${{ secrets.DB }}\nname: x" {
		t.Fatalf("got %q", files["a"])
	}
	plain, _ := r.RenderString("env", "${{ secrets.ONLY }}")
	if plain != "${{ secrets.ONLY }}" {
		t.Fatalf("got %q", plain)
	}
}

func TestActiveDropsDisabledAppAndItsResources(t *testing.T) {
	m, err := Parse([]byte(optionalWorkerYAML))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Active(map[string]string{"worker_mode": "dedicated"}); got != m {
		t.Fatal("an enabled condition should leave the manifest as is")
	}
	a := m.Active(map[string]string{"worker_mode": "embedded"})
	names := func(n int, f func(int) string) []string {
		out := []string{}
		for i := 0; i < n; i++ {
			out = append(out, f(i))
		}
		return out
	}
	if got := names(len(a.Applications), func(i int) string { return a.Applications[i].Name }); !slices.Equal(got, []string{"server"}) {
		t.Fatalf("apps %v", got)
	}
	if got := names(len(a.Volumes), func(i int) string { return a.Volumes[i].Name }); !slices.Equal(got, []string{"data"}) {
		t.Fatalf("volumes %v", got)
	}
	if got := names(len(a.Configs), func(i int) string { return a.Configs[i].Name }); !slices.Equal(got, []string{"app"}) {
		t.Fatalf("configs %v", got)
	}
	if got := names(len(a.Databases), func(i int) string { return a.Databases[i].Name }); !slices.Equal(got, []string{"db"}) {
		t.Fatalf("databases %v", got)
	}
	if len(a.Routes) != 0 {
		t.Fatalf("routes %v", a.Routes)
	}
	if len(m.Applications) != 2 {
		t.Fatal("Active must not modify the original manifest")
	}
}

func TestDisabledAppRendersEmptyAlias(t *testing.T) {
	m, _ := Parse([]byte(optionalWorkerYAML))
	tmpl := m.Applications[0].Env["WORKER"]
	for _, tc := range []struct {
		view AppView
		want string
	}{{AppView{Alias: "w1"}, "w1"}, {AppView{Disabled: true}, ""}} {
		r := NewRenderer(Context{Applications: map[string]AppView{"worker": tc.view}})
		got, err := r.RenderString("WORKER", tmpl)
		if err != nil || got != tc.want {
			t.Fatalf("got %q, %v; want %q", got, err, tc.want)
		}
	}
}

func TestSecretInput(t *testing.T) {
	m, _ := Parse([]byte(optionalWorkerYAML))
	in := m.RenderInputs(map[string]string{"smtp": "MAIL_PW", "worker_mode": "embedded"})
	if in["smtp"] != "${{ secrets.MAIL_PW }}" || in["worker_mode"] != "embedded" {
		t.Fatalf("got %v", in)
	}
	if got := m.SecretNames(map[string]string{"smtp": "MAIL_PW"}); !slices.Equal(got, []string{"MAIL_PW", "SMTP_PASSWORD"}) {
		t.Fatalf("secret names %v", got)
	}
}

func TestConditionMet(t *testing.T) {
	cases := []struct {
		c    *Condition
		v    string
		want bool
	}{
		{nil, "", true},
		{&Condition{Input: "x"}, "true", true},
		{&Condition{Input: "x"}, "false", false},
		{&Condition{Input: "x"}, "", false},
		{&Condition{Input: "x", Equals: "a"}, "a", true},
		{&Condition{Input: "x", In: []string{"a", "b"}}, "b", true},
		{&Condition{Input: "x", In: []string{"a", "b"}}, "c", false},
	}
	for _, tc := range cases {
		if got := tc.c.Met(map[string]string{"x": tc.v}); got != tc.want {
			t.Errorf("%+v with %q: got %v", tc.c, tc.v, got)
		}
	}
}

func TestValidateRefsAndConditions(t *testing.T) {
	cases := map[string]struct{ from, to, want string }{
		"env ref in env":            {`SMTP: "{{ .inputs.smtp }}"`, `SMTP: "${{ env.X }}"`, "only resolved in config files"},
		"config env ref undefined":  {"jwt: ${{ env.JWT }}", "jwt: ${{ env.NOPE }}", "does not define"},
		"bad secret name":           {"${{ secrets.SMTP_PASSWORD }}", "${{ secrets.a.b }}", "not a valid secret name"},
		"unknown option":            {"equals: dedicated}", "equals: remote}", "not an option"},
		"unknown input":             {"when: {input: worker_mode", "when: {input: nope", "unknown input"},
		"primary conditional":       {"  - name: server\n    image: posta\n", "  - name: server\n    image: posta\n    when: {input: worker_mode, equals: embedded}\n", "primary"},
		"generated secret input":    {"type: secret, default", "type: secret, generate: true, default", "cannot be generated"},
		"bad secret default":        {"default: SMTP_PASSWORD}", "default: 9bad}", "not a valid secret name"},
		"select without value":      {"{input: worker_mode, equals: dedicated}", "{input: worker_mode}", "set equals or in"},
		"route host from secret in": {`host: "{{ .inputs.worker_mode }}.example.com"`, `host: "{{ .inputs.smtp }}.example.com"`, "secret input"},
	}
	for name, tc := range cases {
		y := strings.Replace(optionalWorkerYAML, tc.from, tc.to, 1)
		if y == optionalWorkerYAML {
			t.Fatalf("%s: replacement did not apply", name)
		}
		_, err := Parse([]byte(y))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
}
