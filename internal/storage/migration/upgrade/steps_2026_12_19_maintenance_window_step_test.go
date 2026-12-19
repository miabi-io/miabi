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

package upgrade

import (
	"context"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestMaintenanceWindowsStep(t *testing.T) {
	for _, tc := range []struct {
		value string
		open  int64
	}{{"true", 1}, {"false", 0}} {
		t.Run(tc.value, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			if err := db.AutoMigrate(&models.Setting{}, &models.MaintenanceWindow{}); err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&models.Setting{Key: "maintenance_mode", Value: tc.value, Type: models.SettingTypeBool}).Error; err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := maintenanceWindowsStep(context.Background(), db); err != nil {
					t.Fatal(err)
				}
			}
			var windows []models.MaintenanceWindow
			if err := db.Where("ended_at IS NULL").Find(&windows).Error; err != nil {
				t.Fatal(err)
			}
			if int64(len(windows)) != tc.open {
				t.Fatalf("open windows = %d, want %d", len(windows), tc.open)
			}
			if tc.open == 1 && (windows[0].Level != models.MaintenanceFull || windows[0].Source != models.MaintenanceSourceSetting || !windows[0].Started) {
				t.Fatalf("window = %+v", windows[0])
			}
			var left int64
			db.Model(&models.Setting{}).Where("key = ?", "maintenance_mode").Count(&left)
			if left != 0 {
				t.Fatal("the retired setting is still there")
			}
		})
	}
}
