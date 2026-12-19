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

package middlewares

import "testing"

func TestIsWorkspaceRegistryPath(t *testing.T) {
	for p, want := range map[string]bool{
		"/api/v1/workspaces/21/registry":                          true,
		"/api/v1/workspaces/demo/registry/repository/tags/delete": true,
		"/api/v1/workspaces/{workspace}/registry/usage":           true,
		"/api/v1/workspaces/21/registry/../apps":                  false,
		"/api/v1/workspaces/21/apps":                              false,
		"/api/v1/admin/registry/settings":                         false,
		"/api/v1/workspaces/registry":                             false,
	} {
		if got := IsWorkspaceRegistryPath(p); got != want {
			t.Errorf("%s: %v, want %v", p, got, want)
		}
	}
}
