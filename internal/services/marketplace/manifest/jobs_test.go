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
	"strings"
	"testing"
)

const jobsBase = `apiVersion: miabi.io/v1
kind: Template
metadata: { name: demo, displayName: Demo, version: 1.0.0 }
inputs:
  - { key: extra, type: bool }
applications:
  - { name: web, primary: true, image: web, tag: "1" }
  - { name: worker, image: worker, tag: "1", when: { input: extra } }
jobs:
`

func TestJobsParse(t *testing.T) {
	for name, tc := range map[string]struct{ job, err string }{
		"before release":    {`{ name: a, app: web, command: [x], runPolicy: beforeRelease, timeoutSeconds: 600, backoffLimit: 2 }`, ""},
		"on release":        {`{ name: a, app: web, command: [x], runPolicy: onRelease }`, ""},
		"scheduled":         {`{ name: a, app: web, command: [x], schedule: "0 3 * * *", concurrencyPolicy: forbid, when: { input: extra } }`, ""},
		"own image":         {`{ name: a, app: web, command: [x], schedule: "@daily", image: tool, tag: "2" }`, ""},
		"both triggers":     {`{ name: a, app: web, command: [x], schedule: "@daily", runPolicy: onRelease }`, "exactly one"},
		"no trigger":        {`{ name: a, app: web, command: [x] }`, "exactly one"},
		"bad schedule":      {`{ name: a, app: web, command: [x], schedule: "every day" }`, "invalid schedule"},
		"other policy":      {`{ name: a, app: web, command: [x], runPolicy: once }`, "runPolicy must be"},
		"no timeout":        {`{ name: a, app: web, command: [x], runPolicy: beforeRelease }`, "needs timeoutSeconds"},
		"over budget":       {`{ name: a, app: web, command: [x], runPolicy: beforeRelease, timeoutSeconds: 1000, backoffLimit: 1 }`, "must not exceed"},
		"too many retries":  {`{ name: a, app: web, command: [x], runPolicy: onRelease, backoffLimit: 11 }`, "between 0 and 10"},
		"cron retries":      {`{ name: a, app: web, command: [x], schedule: "@daily", backoffLimit: 1 }`, "backoffLimit only"},
		"policy overlap":    {`{ name: a, app: web, command: [x], runPolicy: onRelease, concurrencyPolicy: forbid }`, "concurrencyPolicy only"},
		"unknown app":       {`{ name: a, app: api, command: [x], runPolicy: onRelease }`, "not an application"},
		"no command":        {`{ name: a, app: web, command: [""], runPolicy: onRelease }`, "command is required"},
		"tag without image": {`{ name: a, app: web, command: [x], runPolicy: onRelease, tag: "2" }`, "only valid with image"},
		"unknown secretEnv": {`{ name: a, app: web, command: [x], runPolicy: onRelease, secretEnv: [B] }`, "not declared"},
		"env reference":     {`{ name: a, app: web, command: [x], runPolicy: onRelease, env: { B: "${{ env.C }}" } }`, "only resolved in config files"},
		"unknown input":     {`{ name: a, app: web, command: [x], runPolicy: onRelease, when: { input: nope } }`, "unknown input"},
		"unknown field":     {`{ name: a, app: web, command: [x], runPolicy: onRelease, registry: r }`, "registry"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(jobsBase + "  - " + tc.job + "\n"))
			switch {
			case tc.err == "" && err != nil:
				t.Fatal(err)
			case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
				t.Fatalf("err = %v; want %q", err, tc.err)
			}
		})
	}
}

func TestDuplicateJobName(t *testing.T) {
	job := `  - { name: a, app: web, command: [x], runPolicy: onRelease }` + "\n"
	if _, err := Parse([]byte(jobsBase + job + job)); err == nil || !strings.Contains(err.Error(), "duplicate job") {
		t.Fatalf("err = %v", err)
	}
}

func TestActiveJobs(t *testing.T) {
	m := &Manifest{
		Inputs:       []Input{{Key: "extra", Type: InputBool}},
		Databases:    []Database{{Name: "reports"}},
		Applications: []AppSpec{{Name: "web"}, {Name: "worker", When: &Condition{Input: "extra"}}},
		Jobs: []JobSpec{
			{Name: "always", App: "web"},
			{Name: "optional", App: "web", When: &Condition{Input: "extra"}, Env: map[string]string{"DB": "{{ .databases.reports.uri }}"}},
			{Name: "onworker", App: "worker"},
		},
	}
	if got := m.Active(map[string]string{"extra": "true"}); len(got.Jobs) != 3 || len(got.Databases) != 1 {
		t.Errorf("enabled: jobs = %d, databases = %d", len(got.Jobs), len(got.Databases))
	}
	if got := m.Active(nil); len(got.Jobs) != 1 || got.Jobs[0].Name != "always" || len(got.Databases) != 0 {
		t.Errorf("disabled: jobs = %+v, databases = %d", got.Jobs, len(got.Databases))
	}
}
