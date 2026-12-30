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
	"reflect"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestOrphanedServiceAccountsStep(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := orphanedServiceAccountsStep(context.Background(), db); err != nil {
		t.Fatalf("without the tables: %v", err)
	}
	for _, q := range []string{
		`CREATE TABLE workspaces (id INTEGER PRIMARY KEY)`,
		`CREATE TABLE users (id INTEGER PRIMARY KEY, kind TEXT, service_workspace_id INTEGER, active BOOLEAN)`,
		`CREATE TABLE api_keys (id INTEGER PRIMARY KEY, user_id INTEGER, revoked BOOLEAN)`,
		`INSERT INTO workspaces (id) VALUES (1)`,
		`INSERT INTO users (id, kind, service_workspace_id, active) VALUES
			(1, 'service', 1, true), (2, 'service', 9, true), (3, 'service', NULL, true), (4, 'user', NULL, true)`,
		`INSERT INTO api_keys (id, user_id, revoked) VALUES (1, 1, false), (2, 2, false), (3, 3, false), (4, 4, false)`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := orphanedServiceAccountsStep(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`SELECT id FROM users WHERE active = false`,
		`SELECT user_id FROM api_keys WHERE revoked = true`,
	} {
		var ids []uint
		if err := db.Raw(q).Scan(&ids).Error; err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(ids, []uint{2}) {
			t.Errorf("%s = %v, want [2]", q, ids)
		}
	}
}
