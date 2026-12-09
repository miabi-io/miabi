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

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestPurgeDeletedTemplatesStep(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := purgeDeletedTemplatesStep(context.Background(), db); err != nil {
		t.Fatalf("without the table: %v", err)
	}
	for _, q := range []string{
		`CREATE TABLE templates (id INTEGER PRIMARY KEY, source_id INTEGER NOT NULL, name TEXT NOT NULL,
			version TEXT NOT NULL, deleted_at DATETIME)`,
		`INSERT INTO templates (source_id, name, version, deleted_at) VALUES
			(1, 'temporal', '1.0.0', '2026-12-09 04:38:00'),
			(1, 'grafana', '1.1.0', NULL)`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := purgeDeletedTemplatesStep(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var names []string
	if err := db.Raw(`SELECT name FROM templates ORDER BY name`).Scan(&names).Error; err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0] != "grafana" {
		t.Fatalf("templates left = %v, want [grafana]", names)
	}
}
