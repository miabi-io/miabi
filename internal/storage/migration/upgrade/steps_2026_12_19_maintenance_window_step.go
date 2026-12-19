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
	"time"

	"gorm.io/gorm"
)

// An install upgraded mid-maintenance stays in maintenance: the retired setting becomes an open full window.
func maintenanceWindowsStep(ctx context.Context, db *gorm.DB) error {
	if !db.Migrator().HasTable("settings") || !db.Migrator().HasTable("maintenance_windows") {
		return nil
	}
	tx := db.WithContext(ctx)
	var values []string
	if err := tx.Raw(`SELECT value FROM settings WHERE key = ?`, "maintenance_mode").Scan(&values).Error; err != nil {
		return err
	}
	if len(values) > 0 && values[0] == "true" {
		var open int64
		if err := tx.Raw(`SELECT COUNT(*) FROM maintenance_windows WHERE ended_at IS NULL`).Scan(&open).Error; err != nil {
			return err
		}
		if open == 0 {
			now := time.Now().UTC()
			if err := tx.Exec(
				`INSERT INTO maintenance_windows (level, message, reason, source, starts_at, pause_work, notice_minutes, cancelled, started, created_by, created_by_name, created_at, updated_at)
				 VALUES ('full', '', '', 'setting', ?, false, 0, false, true, 0, '', ?, ?)`, now, now, now,
			).Error; err != nil {
				return err
			}
		}
	}
	return tx.Exec(`DELETE FROM settings WHERE key = ?`, "maintenance_mode").Error
}

func init() {
	steps = append(steps, Step{
		Name:    "maintenance_mode_to_windows",
		Version: "1.10.37",
		Run:     maintenanceWindowsStep,
	})
}
