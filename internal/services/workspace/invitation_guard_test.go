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

type invMemberRow struct {
	ID           uint `gorm:"primaryKey"`
	WorkspaceID  uint
	UserID       uint
	Role         string
	CustomRoleID *uint
	ManagedBy    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (invMemberRow) TableName() string { return "workspace_members" }

// Admin 20 invites; owner 10 can revoke; 50 and 51 are would-be members.
func seedInvites(t *testing.T) *Service {
	t.Helper()
	seedN++
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:wsinv%d?mode=memory&cache=shared", seedN)), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&wsRow{}, &invMemberRow{}, &userRow{}, &models.WorkspaceInvitation{}, &models.UserPin{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&wsRow{ID: 1})
	for uid, role := range map[uint]models.WorkspaceRole{10: models.WorkspaceRoleOwner, 20: models.WorkspaceRoleAdmin} {
		db.Create(&userRow{ID: uid})
		db.Create(&invMemberRow{WorkspaceID: 1, UserID: uid, Role: string(role)})
	}
	db.Create(&userRow{ID: 50})
	db.Create(&userRow{ID: 51})
	s := NewService(repositories.NewWorkspaceRepository(db), repositories.NewUserRepository(db), nil)
	s.SetLimits(func() int { return 0 }, func() bool { return false })
	return s
}

func invite(t *testing.T, s *Service, raw string, role models.WorkspaceRole) *models.WorkspaceInvitation {
	t.Helper()
	inv := &models.WorkspaceInvitation{WorkspaceID: 1, Email: raw + "@x.io", Role: role, TokenHash: hashToken(raw),
		Status: models.InvitationStatusPending, InvitedBy: 20, ExpiresAt: time.Now().Add(time.Hour)}
	if err := s.repo.CreateInvitation(inv); err != nil {
		t.Fatal(err)
	}
	return inv
}

func TestRevokedInvitationCannotBeAccepted(t *testing.T) {
	s := seedInvites(t)
	inv := invite(t, s, "tok-a", models.WorkspaceRoleAdmin)
	if err := s.RevokeInvitation(1, models.WorkspaceRoleDeveloper, inv.ID); !errors.Is(err, ErrOutranked) {
		t.Fatalf("developer revoking an admin invite: %v, want ErrOutranked", err)
	}
	if err := s.RevokeInvitation(2, models.WorkspaceRoleOwner, inv.ID); !errors.Is(err, ErrInvitationNotFound) {
		t.Fatalf("revoking from another workspace: %v, want ErrInvitationNotFound", err)
	}
	if err := s.RevokeInvitation(1, models.WorkspaceRoleOwner, inv.ID); err != nil {
		t.Fatalf("owner revoke: %v", err)
	}
	if _, err := s.Accept("tok-a", 50); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("accepting a revoked invite: %v, want ErrInvalidInvite", err)
	}
}

func TestInvitationDiesWithItsInviter(t *testing.T) {
	s := seedInvites(t)
	invite(t, s, "tok-b", models.WorkspaceRoleAdmin)
	if err := s.repo.RemoveMember(1, 20); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Accept("tok-b", 50); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("accepting after the inviter left: %v, want ErrInvalidInvite", err)
	}
}

func TestInvitationAcceptedOnce(t *testing.T) {
	s := seedInvites(t)
	invite(t, s, "tok-c", models.WorkspaceRoleDeveloper)
	if _, err := s.Accept("tok-c", 50); err != nil {
		t.Fatalf("first accept: %v", err)
	}
	if _, err := s.Accept("tok-c", 51); !errors.Is(err, ErrInvalidInvite) {
		t.Fatalf("second account on the same invite: %v, want ErrInvalidInvite", err)
	}
	if _, err := s.repo.FindMember(1, 50); err != nil {
		t.Errorf("the first account did not join: %v", err)
	}
}
