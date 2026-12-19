//go:build enterprise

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
	"errors"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/enterprise/license"
)

func withAllowance(limits map[string]int, count int, overFor time.Duration) *impl {
	e := withClaims(time.Now().Add(90*24*time.Hour), FlagAnnouncements)
	e.claims.Limits = limits
	e.usage = NodeUsage{Count: count}
	if overFor > 0 {
		since := time.Now().Add(-overFor)
		e.usage.OverSince = &since
	}
	return e
}

func TestNodeAllowanceWarnsThenFreezes(t *testing.T) {
	within := withAllowance(map[string]int{LimitNodeAllowance: 5}, 7, 10*24*time.Hour)
	if !within.Mutable(FlagAnnouncements) || within.Entitlements().State != "valid" {
		t.Fatal("ten days over the allowance must only warn")
	}

	past := withAllowance(map[string]int{LimitNodeAllowance: 5}, 7, 31*24*time.Hour)
	if !past.Has(FlagAnnouncements) {
		t.Fatal("over the allowance keeps licensed features running")
	}
	if past.Mutable(FlagAnnouncements) {
		t.Fatal("more than 30 days over the allowance must freeze licensed configuration")
	}
	if err := past.RequireMutable(FlagAnnouncements); !errors.Is(err, ErrNodeAllowanceExceeded) {
		t.Fatalf("RequireMutable = %v, want ErrNodeAllowanceExceeded", err)
	}
	ent := past.Entitlements()
	if ent.State != "degraded" || ent.DegradedReason != DegradedNodeAllowance {
		t.Fatalf("state = %s (%s), want degraded for the node allowance", ent.State, ent.DegradedReason)
	}

	back := withAllowance(map[string]int{LimitNodeAllowance: 10}, 7, 31*24*time.Hour)
	if !back.Mutable(FlagAnnouncements) {
		t.Fatal("a licence with more nodes must restore write access at once")
	}
}

func TestNoAllowanceNeverFreezes(t *testing.T) {
	for name, limits := range map[string]map[string]int{
		"absent":    {"node_limit": 4},
		"unlimited": {LimitNodeAllowance: -1},
	} {
		if e := withAllowance(limits, 50, 90*24*time.Hour); !e.Mutable(FlagAnnouncements) {
			t.Errorf("%s allowance must never freeze", name)
		}
	}
}

func TestOldEEFeaturesTokensKeepTheirTier(t *testing.T) {
	cases := []struct {
		tier              string
		pro, business, ee bool
	}{
		{"professional", true, false, false},
		{"business", true, true, false},
		{"enterprise", true, true, true},
		{"", true, true, true},
	}
	for _, tc := range cases {
		s := withTierBaselines(license.Snapshot{Tier: tc.tier, Flags: map[string]bool{FlagEEFeatures: true}})
		if s.Flags[FlagProFeatures] != tc.pro || s.Flags[FlagBusinessFeatures] != tc.business || s.Flags[FlagEEFeatures] != tc.ee {
			t.Errorf("tier %q: pro=%v business=%v ee=%v, want %v %v %v", tc.tier,
				s.Flags[FlagProFeatures], s.Flags[FlagBusinessFeatures], s.Flags[FlagEEFeatures], tc.pro, tc.business, tc.ee)
		}
	}
}
