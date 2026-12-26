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

package workspace

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type claimUserRow struct {
	ID              uint `gorm:"primaryKey"`
	Email           string
	AuthSource      string
	EmailVerifiedAt *time.Time
	EmailUnproven   bool
	CreatedAt       time.Time
}

func (claimUserRow) TableName() string { return "users" }

// The invitation is sent at t0; accounts are created before or after it.
func seedClaim(t *testing.T) (*Service, *gorm.DB, *models.WorkspaceInvitation, time.Time) {
	t.Helper()
	seedN++
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:wsclaim%d?mode=memory&cache=shared", seedN)), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&wsRow{}, &invMemberRow{}, &claimUserRow{}, &models.WorkspaceInvitation{}, &models.UserPin{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&wsRow{ID: 1})
	t0 := time.Now().Add(-time.Hour)
	db.Create(&claimUserRow{ID: 20, Email: "admin@corp.com", CreatedAt: t0.Add(-time.Hour)})
	db.Create(&invMemberRow{WorkspaceID: 1, UserID: 20, Role: string(models.WorkspaceRoleAdmin)})
	inv := &models.WorkspaceInvitation{WorkspaceID: 1, Email: "newhire@corp.com", Role: models.WorkspaceRoleDeveloper,
		TokenHash: hashToken("claim"), Status: models.InvitationStatusPending, InvitedBy: 20,
		ExpiresAt: time.Now().Add(time.Hour), CreatedAt: t0}
	if err := db.Create(inv).Error; err != nil {
		t.Fatal(err)
	}
	s := NewService(repositories.NewWorkspaceRepository(db), repositories.NewUserRepository(db), nil)
	s.SetLimits(func() int { return 0 }, func() bool { return false })
	return s, db, inv, t0
}

func addClaimUser(t *testing.T, db *gorm.DB, row claimUserRow) {
	t.Helper()
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
}

func TestInvitationNotClaimableByLaterUnverifiedSignup(t *testing.T) {
	s, db, inv, t0 := seedClaim(t)
	addClaimUser(t, db, claimUserRow{ID: 50, Email: "newhire@corp.com", AuthSource: models.AuthSourceLocal, EmailVerifiedAt: &t0, CreatedAt: t0.Add(time.Minute)})
	if list, err := s.ListInvitationsForUser(50); err != nil || len(list) != 0 {
		t.Fatalf("a later self-signup must not see the invitation: %v %v", list, err)
	}
	if _, err := s.AcceptByID(inv.ID, 50); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("a later self-signup must not accept by id: %v", err)
	}
	if _, err := s.Accept("claim", 50); err != nil {
		t.Fatalf("the emailed token still works: %v", err)
	}
}

func TestInvitationNotClaimableByAnOlderUnprovenAccount(t *testing.T) {
	s, db, inv, t0 := seedClaim(t)
	before := t0.Add(-time.Hour)
	addClaimUser(t, db, claimUserRow{ID: 50, Email: "newhire@corp.com", AuthSource: models.AuthSourceLocal, EmailVerifiedAt: &before, EmailUnproven: true, CreatedAt: before})
	if list, err := s.ListInvitationsForUser(50); err != nil || len(list) != 0 {
		t.Fatalf("an unproven address must not see the invitation: %v %v", list, err)
	}
	if _, err := s.AcceptByID(inv.ID, 50); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("an unproven address must not accept by id: %v", err)
	}
	if _, err := s.Accept("claim", 50); err != nil {
		t.Fatalf("the emailed token still works: %v", err)
	}
}

func TestInvitationClaimableByOlderAccountOrVerifiedIdP(t *testing.T) {
	for name, row := range map[string]claimUserRow{
		"existing account":  {Email: "newhire@corp.com", AuthSource: models.AuthSourceLocal, CreatedAt: time.Now().Add(-48 * time.Hour)},
		"verified oauth":    {Email: "newhire@corp.com", AuthSource: models.AuthSourceOAuth, EmailVerifiedAt: ptrTime(time.Now()), CreatedAt: time.Now()},
		"directory account": {Email: "newhire@corp.com", AuthSource: "saml", CreatedAt: time.Now()},
	} {
		t.Run(name, func(t *testing.T) {
			s, db, inv, _ := seedClaim(t)
			row.ID = 50
			addClaimUser(t, db, row)
			if list, _ := s.ListInvitationsForUser(50); len(list) != 1 {
				t.Fatalf("want the invitation listed, got %d", len(list))
			}
			if _, err := s.AcceptByID(inv.ID, 50); err != nil {
				t.Fatalf("accept: %v", err)
			}
		})
	}
	s, db, inv, _ := seedClaim(t)
	addClaimUser(t, db, claimUserRow{ID: 50, Email: "newhire@corp.com", AuthSource: models.AuthSourceOAuth, CreatedAt: time.Now()})
	if _, err := s.AcceptByID(inv.ID, 50); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("unverified oauth email must not accept by id: %v", err)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
