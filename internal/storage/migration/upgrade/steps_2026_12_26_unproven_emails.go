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

// Sign-up without confirmation stamped email_verified_at at creation; accounts older than signup_source are known only by the audit log.
func unprovenEmailsStep(ctx context.Context, db *gorm.DB) error {
	if !db.Migrator().HasTable("users") {
		return nil
	}
	registered := "signup_source = 'self'"
	if db.Migrator().HasTable("audit_logs") {
		registered = `(signup_source = 'self' OR (signup_source = '' AND EXISTS (
			SELECT 1 FROM audit_logs a WHERE a.actor_id = users.id AND a.action = 'auth.register')))`
	}
	return db.WithContext(ctx).Exec(`UPDATE users SET email_unproven = true
		WHERE auth_source = 'local' AND ` + registered + `
		AND (email_verified_at IS NULL OR email_verified_at <= created_at)`).Error
}

func init() {
	steps = append(steps, Step{
		Name:    "users_email_unproven_backfill",
		Version: "1.10.40",
		Run:     unprovenEmailsStep,
	})
}
