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
	"time"
)

// The portal signs these presets into tokens, so Professional and Business are pinned flag by flag.
func TestPaidTierPresets(t *testing.T) {
	cases := []struct {
		tier  string
		flags []string
		plans int
	}{
		{TierProfessional, []string{
			FlagMultiSSO, FlagSSOHiddenProvider,
			FlagAuditLog, FlagAuditExport, FlagPlatformBackup, FlagRecoveryPoints,
			FlagRegistryS3, FlagPlatformRunners,
			FlagAnalyticsExport, FlagSecurityProfile, FlagProFeatures,
		}, 5},
		{TierBusiness, []string{
			FlagMultiSSO, FlagSSOHiddenProvider,
			FlagAuditLog, FlagAuditExport, FlagPlatformBackup, FlagRecoveryPoints, FlagAnnouncements,
			FlagRegistryS3, FlagPrivateRegistry, FlagPlatformRunners,
			FlagLiveMigration, FlagAnalyticsExport, FlagSecurityProfile, FlagProFeatures,
			FlagSSOSAML, FlagSSOLDAP, FlagSSOGroupMapping, FlagSCIM,
			FlagCustomRoles, FlagResourcePolicies,
			FlagDatabaseSizes, FlagQuotaOverride, FlagUserWorkspaceLimit, FlagUserWorkspaceMembershipLimit,
			FlagPlacementPolicy, FlagSecurityPolicies, FlagBusinessFeatures,
		}, 15},
		{TierEnterprise, includedFlags(), -1},
	}
	for _, tc := range cases {
		p, ok := TierByName(tc.tier)
		if !ok {
			t.Fatalf("tier %q is not defined", tc.tier)
		}
		if !slices.Equal(p.Flags, tc.flags) {
			t.Errorf("%s flags = %v, want %v", tc.tier, p.Flags, tc.flags)
		}
		if p.Limits[LimitPlanLimit] != tc.plans {
			t.Errorf("%s plan cap = %d, want %d", tc.tier, p.Limits[LimitPlanLimit], tc.plans)
		}
		if _, ok := p.Limits[LimitNodeAllowance]; ok {
			t.Errorf("%s sets %s; the allowance is sold per licence and comes only from the token", tc.tier, LimitNodeAllowance)
		}
	}
	if len(Tiers) != 3 {
		t.Errorf("%d tiers defined, want Professional, Business and Enterprise", len(Tiers))
	}
}

func TestHigherTiersIncludeLowerOnes(t *testing.T) {
	for i := 1; i < len(Tiers); i++ {
		for _, f := range Tiers[i-1].Flags {
			if !slices.Contains(Tiers[i].Flags, f) {
				t.Errorf("%s lacks %q, which %s grants", Tiers[i].Name, f, Tiers[i-1].Name)
			}
		}
	}
	for _, tier := range []string{TierProfessional, TierBusiness} {
		if p, _ := TierByName(tier); slices.Contains(p.Flags, FlagEEFeatures) {
			t.Errorf("%s must not grant %s", tier, FlagEEFeatures)
		}
	}
}

// Flag order is signed into tokens, so a flag is only ever appended.
func TestBaselineFlagsComeLast(t *testing.T) {
	names := FlagNames()
	want := []string{FlagEEFeatures, FlagProFeatures, FlagBusinessFeatures}
	if n := len(names); n < 3 || !slices.Equal(names[n-3:], want) {
		t.Errorf("AllFlags must end with %v; got %v", want, names[max(0, len(names)-3):])
	}
}

func TestNodeUsageOverSince(t *testing.T) {
	u := NodeUsage{Count: 6}
	if !u.Over(5) || u.Over(6) || u.Over(-1) {
		t.Fatal("over means strictly more nodes than a non-negative allowance")
	}
	if u.Locked(5, time.Now()) {
		t.Fatal("no over_since recorded yet must not lock")
	}
	since := time.Now().Add(-NodeAllowanceGrace - time.Minute)
	u.OverSince = &since
	if !u.Locked(5, time.Now()) || u.Locked(6, time.Now()) {
		t.Fatal("locks only while still over, after the grace period")
	}
}
