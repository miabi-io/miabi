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

	"gorm.io/gorm"
)

// Deleting a workspace used to leave its service accounts active, with working keys.
func orphanedServiceAccountsStep(ctx context.Context, db *gorm.DB) error {
	for _, table := range []string{"users", "workspaces", "api_keys"} {
		if !db.Migrator().HasTable(table) {
			return nil
		}
	}
	const orphaned = `kind = 'service' AND service_workspace_id IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM workspaces w WHERE w.id = users.service_workspace_id)`
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`UPDATE api_keys SET revoked = true
			WHERE revoked = false AND user_id IN (SELECT id FROM users WHERE ` + orphaned + `)`).Error; err != nil {
			return err
		}
		return tx.Exec(`UPDATE users SET active = false WHERE active = true AND ` + orphaned).Error
	})
}

func init() {
	steps = append(steps, Step{
		Name:    "retire_orphaned_service_accounts",
		Version: "1.10.41",
		Run:     orphanedServiceAccountsStep,
	})
}
