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
package repositories

import (
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type flagRow struct {
	ID      uint
	Name    string
	Enabled bool `gorm:"not null;default:true"`
	Visible bool `gorm:"not null;default:true"`
}

func newFlagDB(t *testing.T, dst ...any) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(dst...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestCreateKeepingFalse(t *testing.T) {
	db := newFlagDB(t, &flagRow{})
	if err := db.Create(&flagRow{Name: "plain"}).Error; err != nil {
		t.Fatal(err)
	}
	var plain flagRow
	db.First(&plain, "name = ?", "plain")
	if !plain.Enabled {
		t.Fatal("sqlite does not apply the column default; the test below would prove nothing")
	}
	for _, tc := range []struct{ enabled, visible bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		row := &flagRow{Name: "row", Enabled: tc.enabled, Visible: tc.visible}
		if err := CreateKeepingFalse(db, row, Flag("enabled", &row.Enabled), Flag("visible", &row.Visible)); err != nil {
			t.Fatal(err)
		}
		var got flagRow
		db.First(&got, row.ID)
		if got.Enabled != tc.enabled || got.Visible != tc.visible || row.Enabled != tc.enabled || row.Visible != tc.visible {
			t.Errorf("want %+v: stored %v/%v, struct %v/%v", tc, got.Enabled, got.Visible, row.Enabled, row.Visible)
		}
	}
}

func TestRepositoryCreatesKeepFalseFlags(t *testing.T) {
	t.Run("oauth provider", func(t *testing.T) {
		r := NewOAuthProviderRepository(newFlagDB(t, &models.OAuthProvider{}))
		p := &models.OAuthProvider{Name: "corp", Enabled: false, AutoRegister: false}
		if err := r.Create(p); err != nil {
			t.Fatal(err)
		}
		got, err := r.FindByID(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Enabled || got.AutoRegister {
			t.Errorf("enabled=%v auto_register=%v, want both false", got.Enabled, got.AutoRegister)
		}
	})
	t.Run("plan", func(t *testing.T) {
		r := NewPlanRepository(newFlagDB(t, &models.Plan{}))
		p := &models.Plan{Name: "legacy", IsActive: false}
		if err := r.Create(p); err != nil {
			t.Fatal(err)
		}
		got, err := r.FindByID(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.IsActive {
			t.Error("is_active stored true, want false")
		}
	})
	t.Run("webhook", func(t *testing.T) {
		r := NewWebhookRepository(newFlagDB(t, &models.Webhook{}))
		w := &models.Webhook{WorkspaceID: 1, Name: "hook", URL: "https://example.com", Enabled: false}
		if err := r.Create(w); err != nil {
			t.Fatal(err)
		}
		got, err := r.FindByID(w.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Enabled {
			t.Error("enabled stored true, want false")
		}
	})
}
