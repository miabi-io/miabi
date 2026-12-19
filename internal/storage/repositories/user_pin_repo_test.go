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
	"errors"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Stand-in for models.Volume, whose Postgres-specific defaults sqlite can't migrate.
type pinVolumeRow struct {
	ID          uint `gorm:"primaryKey"`
	WorkspaceID uint
	Name        string
	DisplayName string
}

func (pinVolumeRow) TableName() string { return "volumes" }

func TestUserPins(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&pinVolumeRow{}, &models.UserPin{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&[]pinVolumeRow{{ID: 1, WorkspaceID: 1, Name: "data"}, {ID: 2, WorkspaceID: 1}, {ID: 3, WorkspaceID: 2}})
	repo := NewUserPinRepository(db)

	if ok, _ := repo.ResourceExists(1, models.PinVolume, 3); ok {
		t.Fatal("a volume of another workspace must not be pinnable")
	}
	for _, id := range []uint{1, 2, 2} {
		if err := repo.Pin(&models.UserPin{UserID: 9, WorkspaceID: 1, Kind: models.PinVolume, ResourceID: id}); err != nil {
			t.Fatalf("pin %d: %v", id, err)
		}
	}
	if pins, _ := repo.List(9, 1); len(pins) != 2 {
		t.Fatalf("pinning twice must not duplicate: got %d pins", len(pins))
	}
	if pins, _ := repo.List(8, 1); len(pins) != 0 {
		t.Fatal("pins belong to the user who made them")
	}

	db.Delete(&pinVolumeRow{}, 2)
	pins, err := repo.List(9, 1)
	if err != nil || len(pins) != 1 || pins[0].ResourceID != 1 || pins[0].Name != "data" {
		t.Fatalf("a deleted volume must drop out of pins: %v %+v", err, pins)
	}
	var left int64
	db.Model(&models.UserPin{}).Count(&left)
	if left != 1 {
		t.Errorf("the stale pin row was not removed: %d rows", left)
	}

	if err := repo.Unpin(9, 1, models.PinVolume, 1); err != nil {
		t.Fatal(err)
	}
	if pins, _ := repo.List(9, 1); len(pins) != 0 {
		t.Errorf("unpin left %d pins", len(pins))
	}
}

func TestUserPinLimit(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&pinVolumeRow{}, &models.UserPin{}); err != nil {
		t.Fatal(err)
	}
	for id := uint(1); id <= MaxPinsPerWorkspace+1; id++ {
		db.Create(&pinVolumeRow{ID: id, WorkspaceID: 1})
	}
	repo := NewUserPinRepository(db)
	pin := func(id uint) error {
		return repo.Pin(&models.UserPin{UserID: 9, WorkspaceID: 1, Kind: models.PinVolume, ResourceID: id})
	}
	for id := uint(1); id <= MaxPinsPerWorkspace; id++ {
		if err := pin(id); err != nil {
			t.Fatalf("pin %d: %v", id, err)
		}
	}
	if err := pin(MaxPinsPerWorkspace + 1); !errors.Is(err, ErrPinLimit) {
		t.Fatalf("pin past the limit: got %v, want ErrPinLimit", err)
	}
	if err := pin(1); err != nil {
		t.Fatalf("re-pinning at the limit must succeed: %v", err)
	}
	db.Delete(&pinVolumeRow{}, 1)
	if err := pin(MaxPinsPerWorkspace + 1); err != nil {
		t.Fatalf("a stale pin must not count toward the limit: %v", err)
	}
}
