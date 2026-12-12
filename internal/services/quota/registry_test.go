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

package quota

import (
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

func TestRegistryQuotaFrom(t *testing.T) {
	cases := []struct {
		name     string
		plan     *models.Plan
		override *models.WorkspaceQuota
		mb       int
		source   string
		ok       bool
	}{
		{"no plan", nil, nil, 0, "", false},
		{"plan inherits the platform", &models.Plan{}, nil, 0, "", false},
		{"plan quota", &models.Plan{MaxRegistryStorageMB: new(2048)}, nil, 2048, "plan", true},
		{"plan unlimited", &models.Plan{MaxRegistryStorageMB: new(-1)}, nil, -1, "plan", true},
		{"plan no pushes", &models.Plan{MaxRegistryStorageMB: new(0)}, nil, 0, "plan", true},
		{"empty override inherits the plan", &models.Plan{MaxRegistryStorageMB: new(2048)}, &models.WorkspaceQuota{}, 2048, "plan", true},
		{"override wins", &models.Plan{MaxRegistryStorageMB: new(2048)}, &models.WorkspaceQuota{MaxRegistryStorageMB: new(8192)}, 8192, "override", true},
		{"override over an inheriting plan", &models.Plan{}, &models.WorkspaceQuota{MaxRegistryStorageMB: new(-1)}, -1, "override", true},
	}
	for _, c := range cases {
		mb, source, ok := registryQuotaFrom(c.plan, c.override)
		if mb != c.mb || source != c.source || ok != c.ok {
			t.Errorf("%s: got (%d, %q, %v), want (%d, %q, %v)", c.name, mb, source, ok, c.mb, c.source, c.ok)
		}
	}
}

func TestRegistryQuotaNeedsEnforcement(t *testing.T) {
	if _, _, _, ok := (&Service{enforce: false}).RegistryQuota(1); ok {
		t.Error("plan registry quota applied with enforcement off")
	}
	if _, _, _, ok := (*Service)(nil).RegistryQuota(1); ok {
		t.Error("nil service resolved a plan registry quota")
	}
}
