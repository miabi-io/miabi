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

// Rows soft-deleted before custom deletes became hard deletes still block re-importing their version.
func purgeDeletedTemplatesStep(ctx context.Context, db *gorm.DB) error {
	if !db.Migrator().HasTable("templates") {
		return nil
	}
	return db.WithContext(ctx).Exec(`DELETE FROM templates WHERE deleted_at IS NOT NULL`).Error
}

func init() {
	steps = append(steps, Step{
		Name:    "purge_soft_deleted_templates",
		Version: "1.10.33",
		Run:     purgeDeletedTemplatesStep,
	})
}
