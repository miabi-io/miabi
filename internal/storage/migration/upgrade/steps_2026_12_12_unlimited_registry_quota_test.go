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

func TestUnlimitedRegistryQuotaStep(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := unlimitedRegistryQuotaStep(context.Background(), db); err != nil {
		t.Fatalf("without the table: %v", err)
	}
	for _, q := range []string{
		`CREATE TABLE plans (id INTEGER PRIMARY KEY, name TEXT NOT NULL, system BOOLEAN NOT NULL, max_registry_storage_mb INTEGER)`,
		`INSERT INTO plans (name, system, max_registry_storage_mb) VALUES
			('Unlimited', true, NULL), ('Pro', false, NULL), ('Team', false, 2048)`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}

	for range 2 {
		if err := unlimitedRegistryQuotaStep(context.Background(), db); err != nil {
			t.Fatal(err)
		}
	}
	var rows []struct {
		Name  string
		Quota *int `gorm:"column:max_registry_storage_mb"`
	}
	if err := db.Raw(`SELECT name, max_registry_storage_mb FROM plans ORDER BY id`).Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	want := map[string]*int{"Unlimited": new(-1), "Pro": nil, "Team": new(2048)}
	for _, r := range rows {
		w := want[r.Name]
		if (w == nil) != (r.Quota == nil) || (w != nil && *w != *r.Quota) {
			t.Fatalf("%s quota = %v, want %v", r.Name, r.Quota, w)
		}
	}
}
