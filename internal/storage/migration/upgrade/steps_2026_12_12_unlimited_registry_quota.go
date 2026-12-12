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

// A NULL registry quota means the platform quota, which must never block the system workspace.
func unlimitedRegistryQuotaStep(ctx context.Context, db *gorm.DB) error {
	if !db.Migrator().HasTable("plans") || !db.Migrator().HasColumn("plans", "max_registry_storage_mb") {
		return nil
	}
	return db.WithContext(ctx).Exec(
		`UPDATE plans SET max_registry_storage_mb = -1 WHERE system = ? AND max_registry_storage_mb IS NULL`, true,
	).Error
}

func init() {
	steps = append(steps, Step{
		Name:    "unlimited_plan_registry_quota",
		Version: "1.10.34",
		Run:     unlimitedRegistryQuotaStep,
	})
}
