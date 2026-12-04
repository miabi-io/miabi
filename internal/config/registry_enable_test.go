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

package config

import (
	"os"
	"testing"
)

func TestRegistryEnablementFromEnv(t *testing.T) {
	cases := []struct {
		name        string
		enabled     *string
		host        string
		wantEnabled bool
		wantSet     bool
	}{
		{"nothing set leaves it to the UI", nil, "", false, false},
		{"host alone enables", nil, "registry.example.com", true, true},
		{"blank host does not enable", nil, "  ", false, false},
		{"explicit false beats a host", ptr("false"), "registry.example.com", false, true},
		{"explicit true without host", ptr("true"), "", true, true},
		{"empty enabled does not veto a host", ptr(""), "registry.example.com", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MIABI_REGISTRY_HOST", tc.host)
			if tc.enabled != nil {
				t.Setenv("MIABI_REGISTRY_ENABLED", *tc.enabled)
			} else {
				unsetEnv(t, "MIABI_REGISTRY_ENABLED")
			}
			if got := registryEnabled(); got != tc.wantEnabled {
				t.Errorf("registryEnabled() = %v, want %v", got, tc.wantEnabled)
			}
			if got := registryEnabledSet() || registryHostSet(); got != tc.wantSet {
				t.Errorf("EnabledSet = %v, want %v", got, tc.wantSet)
			}
		})
	}
}

func ptr(s string) *string { return &s }

func unsetEnv(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "")
	os.Unsetenv(key)
}
