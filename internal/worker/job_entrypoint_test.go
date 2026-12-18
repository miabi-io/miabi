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

package worker

import (
	"slices"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

func TestJobEntrypoint(t *testing.T) {
	tini := []string{"/tini", "--"}
	app := &models.Application{SourceType: models.AppSourceImage, Entrypoint: tini}
	cases := []struct {
		name string
		job  []string
		app  *models.Application
		pull bool
		want []string
	}{
		{"inherits the app override", nil, app, false, tini},
		{"an empty list counts as unset", []string{}, app, false, tini},
		{"own entrypoint wins", []string{"/bin/sh"}, app, false, []string{"/bin/sh"}},
		{"cleared entrypoint wins", []string{""}, app, false, []string{""}},
		{"a custom image keeps its own", nil, app, true, nil},
		{"buildpack app never passes one on", nil, &models.Application{SourceType: models.AppSourceGit, BuildMethod: models.BuildBuildpack, Entrypoint: tini}, false, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := jobEntrypoint(&models.Job{Entrypoint: tc.job, Pull: tc.pull}, tc.app); !slices.Equal(got, tc.want) {
				t.Errorf("entrypoint = %q, want %q", got, tc.want)
			}
		})
	}
}
