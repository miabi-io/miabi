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
package repositories

import (
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// A stale preloaded EnvVars slice saved back used to re-insert the rows apply had just deleted.
func TestApplicationUpdateKeepsDeletedEnvVarsDeleted(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// SQLite rejects the uid column's Postgres-only default, so it is dropped from the migrator's DDL.
	_ = db.Callback().Raw().Before("gorm:raw").Register("test:sqlite_uid", func(tx *gorm.DB) {
		if sql := tx.Statement.SQL.String(); strings.Contains(sql, "gen_random_uuid()") {
			tx.Statement.SQL.Reset()
			tx.Statement.SQL.WriteString(strings.ReplaceAll(sql, " DEFAULT gen_random_uuid()", ""))
		}
	})
	if err := db.AutoMigrate(&models.Application{}, &models.AppEnvVar{}, &models.AppPort{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	r := NewApplicationRepository(db)
	app := &models.Application{WorkspaceID: 1, Name: "web", Image: "nginx",
		EnvVars: []models.AppEnvVar{{Key: "KEEP", Value: "1"}, {Key: "DROP", Value: "2"}},
		Ports:   []models.AppPort{{ContainerPort: 80}}}
	if err := db.Create(app).Error; err != nil {
		t.Fatal(err)
	}
	loaded, err := r.FindByID(app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteEnvVar(app.ID, "DROP"); err != nil {
		t.Fatal(err)
	}
	loaded.Image = "nginx:alpine"
	if err := r.Update(loaded); err != nil {
		t.Fatal(err)
	}
	vars, err := r.ListEnvVars(app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(vars) != 1 || vars[0].Key != "KEEP" {
		t.Errorf("env after update = %+v, want only KEEP", vars)
	}
	got, err := r.FindByID(app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Image != "nginx:alpine" || len(got.Ports) != 1 {
		t.Errorf("image %q, %d ports; want nginx:alpine and the port kept", got.Image, len(got.Ports))
	}
}
