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

func entrypointApp(t *testing.T, entrypoint string) *d.ResourceSet {
	t.Helper()
	set, err := d.Parse([]byte("apiVersion: miabi.io/v1\nkind: Application\nmetadata: { name: web }\nspec:\n  image: nginx\n" + entrypoint))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func TestEntrypointParses(t *testing.T) {
	set := entrypointApp(t, "  entrypoint: [/tini, --]\n")
	if got := set.All()[0].Application.Entrypoint; len(got) != 2 || got[0] != "/tini" {
		t.Errorf("entrypoint = %q", got)
	}
}

func TestEntrypointChangesConverge(t *testing.T) {
	none := entrypointApp(t, "")
	tini := entrypointApp(t, "  entrypoint: [/tini, --]\n")
	cleared := entrypointApp(t, "  entrypoint: [\"\"]\n")
	if !d.BuildPlan(tini, none, d.PlanOptions{}).HasChanges() {
		t.Error("adding an entrypoint did not plan a change")
	}
	if !d.BuildPlan(cleared, none, d.PlanOptions{}).HasChanges() {
		t.Error(`clearing the image entrypoint with [""] did not plan a change`)
	}
	if d.BuildPlan(tini, entrypointApp(t, "  entrypoint: [/tini, --]\n"), d.PlanOptions{}).HasChanges() {
		t.Error("an unchanged entrypoint planned a change")
	}
}

func TestEntrypointRefusedOnBuildpackBuilds(t *testing.T) {
	_, err := d.Parse([]byte("apiVersion: miabi.io/v1\nkind: Application\nmetadata: { name: web }\nspec:\n  source: { git: https://x/y, buildMethod: buildpack }\n  entrypoint: [/tini]\n"))
	if err == nil || !strings.Contains(err.Error(), "buildMethod: buildpack") {
		t.Errorf("error = %v", err)
	}
	if _, err := d.Parse([]byte("apiVersion: miabi.io/v1\nkind: Application\nmetadata: { name: web }\nspec:\n  source: { git: https://x/y, buildMethod: dockerfile }\n  entrypoint: [/tini]\n")); err != nil {
		t.Errorf("dockerfile build with entrypoint: %v", err)
	}
}
