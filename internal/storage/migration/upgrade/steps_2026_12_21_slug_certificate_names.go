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
	"fmt"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/slug"
	"gorm.io/gorm"
)

// Managed certificates were named after their domain ("shop.example.com"), which a manifest cannot reference; routes and clusters hold IDs, so a rename breaks nothing.
func slugCertificateNamesStep(ctx context.Context, db *gorm.DB) error {
	if !db.Migrator().HasTable("certificates") {
		return nil
	}
	tx := db.WithContext(ctx)
	var rows []struct {
		ID          uint
		WorkspaceID uint
		Name        string
	}
	if err := tx.Raw(`SELECT id, workspace_id, name FROM certificates ORDER BY id`).Scan(&rows).Error; err != nil {
		return err
	}
	taken := map[uint]map[string]bool{}
	for _, r := range rows {
		if taken[r.WorkspaceID] == nil {
			taken[r.WorkspaceID] = map[string]bool{}
		}
		taken[r.WorkspaceID][r.Name] = true
	}
	for _, r := range rows {
		if slug.IsValid(r.Name) {
			continue
		}
		base := slug.Make(r.Name, fmt.Sprintf("certificate-%d", r.ID))
		name := base
		for i := 2; taken[r.WorkspaceID][name]; i++ {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		if err := tx.Exec(`UPDATE certificates SET name = ? WHERE id = ?`, name, r.ID).Error; err != nil {
			return err
		}
		taken[r.WorkspaceID][name] = true
		logger.Info("renamed certificate to a slug", "id", r.ID, "workspace", r.WorkspaceID, "from", r.Name, "to", name)
	}
	return nil
}

func init() {
	steps = append(steps, Step{
		Name:    "slug_certificate_names",
		Version: "1.10.37",
		Run:     slugCertificateNamesStep,
	})
}
