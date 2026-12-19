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
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type sysWorkspaceRow struct {
	ID        uint `gorm:"primaryKey"`
	Name      string
	System    bool
	OwnerID   uint
	UpdatedAt time.Time
}

func (sysWorkspaceRow) TableName() string { return "workspaces" }

type sysMemberRow struct {
	ID           uint `gorm:"primaryKey"`
	WorkspaceID  uint `gorm:"uniqueIndex:idx_ws_user"`
	UserID       uint `gorm:"uniqueIndex:idx_ws_user"`
	Role         string
	CustomRoleID *uint
	ManagedBy    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (sysMemberRow) TableName() string { return "workspace_members" }

type sysUserRow struct {
	ID                  uint `gorm:"primaryKey"`
	Email               string
	Role                string
	Kind                string
	Active              bool
	ScheduledDeletionAt *time.Time
}

func (sysUserRow) TableName() string { return "users" }

type auditSink struct{ entries []audit.Entry }

func (a *auditSink) Record(e audit.Entry) { a.entries = append(a.entries, e) }

const (
	sysWS    = uint(1)
	tenantWS = uint(2)
)

func seedSystem(t *testing.T, users []sysUserRow, members []sysMemberRow, owner uint) (*Service, *gorm.DB, *auditSink) {
	t.Helper()
	seedN++
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:wssys%d?mode=memory&cache=shared", seedN)), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&sysWorkspaceRow{}, &sysMemberRow{}, &sysUserRow{}, &models.UserPin{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&sysWorkspaceRow{ID: sysWS, Name: "system", System: true, OwnerID: owner})
	db.Create(&sysWorkspaceRow{ID: tenantWS, Name: "acme", OwnerID: owner})
	for i := range users {
		if users[i].Kind == "" {
			users[i].Kind = models.UserKindHuman
		}
		users[i].Active = true
		db.Create(&users[i])
	}
	for i := range members {
		db.Create(&members[i])
	}
	sink := &auditSink{}
	s := NewService(repositories.NewWorkspaceRepository(db), repositories.NewUserRepository(db), nil)
	s.SetAudit(sink)
	return s, db, sink
}

func member(t *testing.T, db *gorm.DB, ws, user uint) *sysMemberRow {
	t.Helper()
	var m sysMemberRow
	if err := db.Where("workspace_id = ? AND user_id = ?", ws, user).First(&m).Error; err != nil {
		return nil
	}
	return &m
}

func admin(id uint) sysUserRow {
	return sysUserRow{ID: id, Email: fmt.Sprintf("u%d@example.com", id), Role: string(models.SystemRoleAdmin)}
}

func plain(id uint) sysUserRow {
	return sysUserRow{ID: id, Email: fmt.Sprintf("u%d@example.com", id), Role: string(models.SystemRoleUser)}
}

func TestSyncSystemMembersConverges(t *testing.T) {
	custom := uint(5)
	svcAccount := sysUserRow{ID: 6, Email: "sa@example.com", Role: string(models.SystemRoleAdmin), Kind: models.UserKindService}
	s, db, sink := seedSystem(t,
		[]sysUserRow{admin(1), admin(2), admin(3), plain(4), svcAccount, plain(7)},
		[]sysMemberRow{
			{WorkspaceID: sysWS, UserID: 1, Role: "owner"},
			{WorkspaceID: sysWS, UserID: 3, Role: "viewer", CustomRoleID: &custom},
			{WorkspaceID: sysWS, UserID: 4, Role: "developer"},
			{WorkspaceID: sysWS, UserID: 6, Role: "viewer"},
			{WorkspaceID: tenantWS, UserID: 7, Role: "viewer"},
		}, 1)
	if err := s.SyncSystemMembers(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uint]string{1: "owner", 2: "admin", 3: "admin"} {
		m := member(t, db, sysWS, id)
		if m == nil || m.Role != want || m.ManagedBy != ManagedByPlatformAdmin || m.CustomRoleID != nil {
			t.Fatalf("admin %d: %+v, want %s managed with no custom role", id, m, want)
		}
	}
	if member(t, db, sysWS, 4) != nil {
		t.Fatal("a non-admin stayed in the system workspace")
	}
	if m := member(t, db, sysWS, 6); m == nil || m.Role != "viewer" || m.ManagedBy != "" {
		t.Fatalf("a service account's scoped membership changed: %+v", m)
	}
	if member(t, db, tenantWS, 7) == nil {
		t.Fatal("another workspace was touched")
	}
	if len(sink.entries) != 3 || sink.entries[0].Metadata["reason"] != "platform-admin-sync" {
		t.Fatalf("audit: %+v", sink.entries)
	}
	before := len(sink.entries)
	if err := s.SyncSystemMembers(); err != nil || len(sink.entries) != before {
		t.Fatalf("a second sync changed something: %v, %d entries", err, len(sink.entries)-before)
	}
}

func TestDemotedOwnerHandsOver(t *testing.T) {
	s, db, _ := seedSystem(t, []sysUserRow{admin(1), plain(2), admin(3)},
		[]sysMemberRow{{WorkspaceID: sysWS, UserID: 1, Role: "owner"}}, 1)
	db.Model(&sysUserRow{}).Where("id = ?", 1).Update("role", models.SystemRoleUser)
	if err := s.SyncSystemMember(1); err != nil {
		t.Fatal(err)
	}
	if member(t, db, sysWS, 1) != nil {
		t.Fatal("the demoted owner is still a member")
	}
	if m := member(t, db, sysWS, 3); m == nil || m.Role != "owner" {
		t.Fatalf("successor: %+v", m)
	}
	var ws sysWorkspaceRow
	db.First(&ws, sysWS)
	if ws.OwnerID != 3 {
		t.Fatalf("owner_id: %d", ws.OwnerID)
	}
}

func TestOwnerWithoutSuccessorStays(t *testing.T) {
	s, db, _ := seedSystem(t, []sysUserRow{plain(1)}, []sysMemberRow{{WorkspaceID: sysWS, UserID: 1, Role: "owner"}}, 1)
	if err := s.SyncSystemMember(1); !errors.Is(err, ErrSystemNoSuccessor) {
		t.Fatalf("err = %v", err)
	}
	if member(t, db, sysWS, 1) == nil {
		t.Fatal("the only owner was removed")
	}
}

func TestScheduledDeletionLeaves(t *testing.T) {
	when := time.Now().Add(time.Hour)
	leaving := admin(2)
	leaving.ScheduledDeletionAt = &when
	s, db, _ := seedSystem(t, []sysUserRow{admin(1), leaving},
		[]sysMemberRow{{WorkspaceID: sysWS, UserID: 1, Role: "owner"}, {WorkspaceID: sysWS, UserID: 2, Role: "admin"}}, 1)
	if err := s.SyncSystemMember(2); err != nil || member(t, db, sysWS, 2) != nil {
		t.Fatalf("an admin pending deletion stayed: %v", err)
	}
}

func TestSystemWorkspaceGuards(t *testing.T) {
	svcAccount := sysUserRow{ID: 6, Email: "sa@example.com", Role: string(models.SystemRoleUser), Kind: models.UserKindService}
	s, _, _ := seedSystem(t, []sysUserRow{admin(1), admin(2), svcAccount},
		[]sysMemberRow{
			{WorkspaceID: sysWS, UserID: 1, Role: "owner"}, {WorkspaceID: sysWS, UserID: 2, Role: "admin"},
			{WorkspaceID: sysWS, UserID: 6, Role: "developer"}, {WorkspaceID: tenantWS, UserID: 1, Role: "owner"},
			{WorkspaceID: tenantWS, UserID: 2, Role: "admin"},
		}, 1)
	owner := models.WorkspaceRoleOwner
	if err := s.UpdateMemberRole(sysWS, owner, 2, models.WorkspaceRoleDeveloper); !errors.Is(err, ErrSystemRoleFloor) {
		t.Fatalf("role below admin: %v", err)
	}
	if err := s.AssignCustomRole(sysWS, owner, 2, 9, models.WorkspaceRoleAdmin); !errors.Is(err, ErrSystemRoleFloor) {
		t.Fatalf("custom role: %v", err)
	}
	if err := s.RemoveMember(sysWS, owner, 2); !errors.Is(err, ErrSystemMembership) {
		t.Fatalf("manual remove: %v", err)
	}
	if _, _, err := s.Invite(sysWS, owner, 1, "new@example.com", models.WorkspaceRoleAdmin); !errors.Is(err, ErrSystemMembership) {
		t.Fatalf("invite: %v", err)
	}
	if err := s.UpdateMemberRole(sysWS, owner, 6, models.WorkspaceRoleViewer); err != nil {
		t.Fatalf("a service account keeps a scoped role: %v", err)
	}
	if err := s.UpdateMemberRole(sysWS, owner, 2, models.WorkspaceRoleOwner); err != nil {
		t.Fatalf("admin to owner stays allowed: %v", err)
	}
	if err := s.UpdateMemberRole(tenantWS, owner, 2, models.WorkspaceRoleViewer); err != nil {
		t.Fatalf("other workspaces are unaffected: %v", err)
	}
}
