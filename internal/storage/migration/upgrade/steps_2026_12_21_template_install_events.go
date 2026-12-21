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

// Installs that predate the event log get an installed event at their creation time, so totals start from real history.
func templateInstallEventsStep(ctx context.Context, db *gorm.DB) error {
	if !db.Migrator().HasTable("template_installs") || !db.Migrator().HasTable("template_install_events") {
		return nil
	}
	return db.WithContext(ctx).Exec(`INSERT INTO template_install_events (occurred_at, install_id, workspace_id, template_name, source, version, from_version, action, reason, error)
SELECT ti.created_at, ti.id, ti.workspace_id, ti.template_name, ti.source, ti.version, '', 'installed', '', ''
FROM template_installs ti
WHERE NOT EXISTS (SELECT 1 FROM template_install_events e WHERE e.install_id = ti.id AND e.action = 'installed')`).Error
}

func init() {
	steps = append(steps, Step{
		Name:    "template_install_events_backfill",
		Version: "1.10.38",
		Run:     templateInstallEventsStep,
	})
}
