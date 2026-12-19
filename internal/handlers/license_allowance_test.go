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

package handlers

import (
	"slices"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/enterprise"
)

func TestNodeAllowanceWarnings(t *testing.T) {
	since := time.Now().Add(-10 * 24 * time.Hour)
	limits := map[string]int{enterprise.LimitNodeAllowance: 5}
	cases := []struct {
		name string
		ent  enterprise.Entitlements
		want []string
	}{
		{"within the allowance", enterprise.Entitlements{State: "valid", Limits: limits,
			NodeUsage: &enterprise.NodeUsage{Count: 5}}, []string{}},
		{"over, still writable", enterprise.Entitlements{State: "valid", Limits: limits,
			NodeUsage: &enterprise.NodeUsage{Count: 7, OverSince: &since}}, []string{"over_node_allowance"}},
		{"over for too long", enterprise.Entitlements{State: "degraded", DegradedReason: enterprise.DegradedNodeAllowance, Limits: limits,
			NodeUsage: &enterprise.NodeUsage{Count: 7, OverSince: &since}}, []string{"node_allowance_read_only"}},
		{"no allowance on the licence", enterprise.Entitlements{State: "valid", Limits: map[string]int{},
			NodeUsage: &enterprise.NodeUsage{Count: 40}}, []string{}},
	}
	for _, tc := range cases {
		if got := warnings(tc.ent); !slices.Equal(got, tc.want) {
			t.Errorf("%s: warnings = %v, want %v", tc.name, got, tc.want)
		}
	}
	view := nodeAllowance(cases[1].ent)
	if view.Used != 7 || view.Limit != 5 || view.ReadOnlyFrom == nil || !view.ReadOnlyFrom.Equal(since.Add(enterprise.NodeAllowanceGrace)) {
		t.Errorf("nodeAllowance = %+v", view)
	}
}
