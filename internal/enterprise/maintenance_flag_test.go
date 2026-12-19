// Copyright (c) 2026 Jonas Kaninda. All rights reserved.
//
// This file is part of Miabi Enterprise Edition.
//
// This file is licensed under the Miabi Enterprise License, not the GNU Affero
// General Public License. You may use it only with a valid Miabi Enterprise
// subscription and under the terms in internal/enterprise/LICENSE.md.
//
// SPDX-License-Identifier: LicenseRef-Miabi-Enterprise

package enterprise

import (
	"slices"
	"testing"
)

func TestMaintenanceSchedulingEntitlement(t *testing.T) {
	if !IsKnownFlag(FlagMaintenanceScheduling) {
		t.Fatalf("%s is missing from AllFlags, so no license can grant it", FlagMaintenanceScheduling)
	}
	// Flag order is signed into tokens, so a new flag only ever goes after ee_features.
	names := FlagNames()
	if slices.Index(names, FlagMaintenanceScheduling) < slices.Index(names, FlagEEFeatures) {
		t.Errorf("%s must come after %s in AllFlags", FlagMaintenanceScheduling, FlagEEFeatures)
	}
	for _, tier := range []string{TierBusiness, TierEnterprise} {
		p, ok := TierByName(tier)
		if !ok {
			t.Fatalf("tier %q is not defined", tier)
		}
		if !slices.Contains(p.Flags, FlagMaintenanceScheduling) {
			t.Errorf("tier %q does not grant %s", tier, FlagMaintenanceScheduling)
		}
	}
	if p, _ := TierByName(TierProfessional); slices.Contains(p.Flags, FlagMaintenanceScheduling) {
		t.Errorf("tier %q should not grant %s", TierProfessional, FlagMaintenanceScheduling)
	}
}
