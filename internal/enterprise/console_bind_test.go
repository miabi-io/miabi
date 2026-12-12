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
)

// consoleBound fakes the settings read with a fresh cache entry, so no database is needed.
func consoleBound(connected string) *impl {
	c := activeClaims("", "")
	c.Console = "console.miabi.io"
	c.Flags = []string{FlagSSOSAML, FlagBilling}
	e := bind("https://a.example.com", "mbi_1", c)
	e.consoleHost, e.consoleRead = normalizeHost(connected), time.Now()
	return e
}

func TestConsoleBindingPendingGrantsOnlyBilling(t *testing.T) {
	e := consoleBound("")
	if !e.Has(FlagBilling) || e.Require(FlagBilling) != nil {
		t.Fatal("a console-bound license must grant billing before enrolment, or it could never enrol")
	}
	if e.Has(FlagSSOSAML) || !errors.Is(e.Require(FlagSSOSAML), ErrLicenseConsolePending) {
		t.Fatal("other features wait for the enrolment")
	}
	ent := e.Entitlements()
	if ent.BindingError != BindingConsolePending || len(ent.Flags) != 1 || !ent.Flags[FlagBilling] || ent.Console != "console.miabi.io" {
		t.Fatalf("entitlements %+v", ent)
	}
}

func TestConsoleBindingEnrolled(t *testing.T) {
	e := consoleBound("https://Console.Miabi.io/")
	if !e.Has(FlagSSOSAML) || e.Require(FlagSSOSAML) != nil || e.Entitlements().BindingError != "" {
		t.Fatal("enrolled to the licensed console grants everything")
	}
}

func TestConsoleBindingOtherConsole(t *testing.T) {
	e := consoleBound("https://console.attacker.example")
	if e.Has(FlagBilling) || e.Has(FlagSSOSAML) || !errors.Is(e.Require(FlagBilling), ErrLicenseBindingMismatch) {
		t.Fatal("enrolled elsewhere grants nothing")
	}
	if ent := e.Entitlements(); ent.State != StateBindingMismatch || ent.BindingError != BindingErrorConsole {
		t.Fatalf("entitlements %+v", ent)
	}
}

func TestUnboundLicenseIgnoresConsole(t *testing.T) {
	e := bind("https://a.example.com", "mbi_1", activeClaims("", ""))
	e.consoleHost, e.consoleRead = "console.attacker.example", time.Now()
	if !e.Has(FlagSSOSAML) {
		t.Fatal("only a console claim makes the connection matter")
	}
}
