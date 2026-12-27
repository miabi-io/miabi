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

package oauth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/models"
)

func TestSSORefusesAnUnprovenAccount(t *testing.T) {
	s, db, idp := registerService(t, "victim@acme.test")
	now := time.Now()
	squatter := &models.User{Name: "squatter", Email: "victim@acme.test", PasswordHash: "x", Role: models.SystemRoleUser,
		Active: true, SignupSource: models.SignupSourceSelf, EmailVerifiedAt: &now, EmailUnproven: true}
	if err := db.Create(squatter).Error; err != nil {
		t.Fatal(err)
	}
	idp.assert(verifiedClaims("victim-sub", "victim@acme.test"))
	if _, err := authenticate(s, idp); !errors.Is(err, models.ErrEmailUnproven) {
		t.Fatalf("oauth err = %v, want ErrEmailUnproven", err)
	}
	if _, err := s.ProvisionSSOUser(context.Background(), "victim@acme.test", "Victim", ""); !errors.Is(err, models.ErrEmailUnproven) {
		t.Fatalf("saml err = %v, want ErrEmailUnproven", err)
	}
	var links int64
	db.Model(&models.UserIdentity{}).Count(&links)
	if links != 0 {
		t.Fatalf("%d identities linked, want none", links)
	}

	if err := db.Model(squatter).Update("email_unproven", false).Error; err != nil {
		t.Fatal(err)
	}
	if u, err := authenticate(s, idp); err != nil || u.ID != squatter.ID {
		t.Fatalf("got %v, %v; want a proven account linked", u, err)
	}
}

func TestSSORegistrationRecordsWhetherTheEmailIsProven(t *testing.T) {
	for name, tc := range map[string]struct{ verified, trusted, unproven bool }{
		"verified":           {verified: true},
		"unverified":         {unproven: true},
		"trusted unverified": {trusted: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, idp := registerService(t, "new@acme.test")
			idp.assert(map[string]any{"sub": "new-sub", "email": "new@acme.test", "email_verified": tc.verified})
			p := providerFor(idp, nil)
			p.AllowUnverifiedEmail = tc.trusted
			u, err := s.Authenticate(context.Background(), p, "code", "http://localhost/cb")
			if err != nil {
				t.Fatal(err)
			}
			if u.EmailUnproven != tc.unproven {
				t.Fatalf("unproven = %v, want %v", u.EmailUnproven, tc.unproven)
			}
			if again, err := s.Authenticate(context.Background(), p, "code", "http://localhost/cb"); err != nil || again.ID != u.ID {
				t.Fatalf("returning user: %v, %v", again, err)
			}
		})
	}
}
