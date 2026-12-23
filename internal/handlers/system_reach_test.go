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
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type reachWsRow struct {
	ID        uint `gorm:"primaryKey"`
	Name      string
	System    bool
	DeletedAt gorm.DeletedAt
}

func (reachWsRow) TableName() string { return "workspaces" }

type reachMemberRow struct {
	ID          uint `gorm:"primaryKey"`
	WorkspaceID uint
	UserID      uint
	Role        string
	CreatedAt   time.Time
}

func (reachMemberRow) TableName() string { return "workspace_members" }

func TestReachesSystemWorkspace(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&reachWsRow{}, &reachMemberRow{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&reachWsRow{ID: 1, Name: "system", System: true})
	db.Create(&reachWsRow{ID: 2, Name: "acme"})
	db.Create(&reachMemberRow{WorkspaceID: 1, UserID: 10, Role: "admin"})
	db.Create(&reachMemberRow{WorkspaceID: 2, UserID: 20, Role: "owner"})
	ws := repositories.NewWorkspaceRepository(db)
	sys, acme := uint(1), uint(2)
	for _, tc := range []struct {
		name   string
		user   uint
		bound  *uint
		expect bool
	}{
		{"account-wide key of a system member", 10, nil, true},
		{"key bound to the system workspace", 10, &sys, true},
		{"key bound elsewhere by a system member", 10, &acme, false},
		{"account-wide key of a tenant", 20, nil, false},
	} {
		if got := reachesSystemWorkspace(ws, tc.user, tc.bound); got != tc.expect {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.expect)
		}
	}
}
