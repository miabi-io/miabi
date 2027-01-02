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

package marketplace

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/database"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/gorm"
)

var installedAt = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

func uninstallService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	s, db := historyService(t)
	// SQLite rejects the Postgres-only uid default.
	err := db.Callback().Raw().Before("gorm:raw").Register("strip_uid_default", func(tx *gorm.DB) {
		if sql := tx.Statement.SQL.String(); strings.Contains(sql, "gen_random_uuid()") {
			tx.Statement.SQL.Reset()
			tx.Statement.SQL.WriteString(strings.ReplaceAll(sql, " DEFAULT gen_random_uuid()", ""))
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.TemplateInstall{}, &models.DatabaseInstance{}, &models.Database{}, &models.DatabaseInstanceLink{}); err != nil {
		t.Fatal(err)
	}
	s.dbs = database.NewService(repositories.NewDatabaseRepository(db), nil, nil)
	return s, db
}

func mustCreate(t *testing.T, db *gorm.DB, rows ...any) {
	t.Helper()
	for _, r := range rows {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestUninstallKeepsAnInstanceHostingOtherDatabases(t *testing.T) {
	otherApp := uint(99)
	cases := map[string]models.Database{
		"created after the install": {Name: "guest", CreatedAt: installedAt.Add(time.Hour)},
		"attached to another app":   {Name: "guest", CreatedAt: installedAt.Add(-time.Second), ApplicationID: &otherApp},
		"declared by a manifest": {Name: "guest", CreatedAt: installedAt.Add(-time.Second),
			Metadata: models.Metadata{models.MetaDeclarativeName: "guest"}},
	}
	for name, guest := range cases {
		t.Run(name, func(t *testing.T) {
			s, db := uninstallService(t)
			guest.ID, guest.WorkspaceID, guest.InstanceID = 2, 1, 5
			mustCreate(t, db,
				&models.DatabaseInstance{ID: 5, WorkspaceID: 1, Name: "pg", Engine: models.DBEnginePostgres, Status: models.DBStatusStopped},
				&models.Database{ID: 1, WorkspaceID: 1, InstanceID: 5, Name: "own", CreatedAt: installedAt.Add(-time.Minute)},
				&guest,
				&models.TemplateInstall{ID: 3, WorkspaceID: 1, DatabaseIDs: []uint{5}, CreatedAt: installedAt})

			res, err := s.Uninstall(context.Background(), 1, 3)
			if err != nil {
				t.Fatal(err)
			}
			if res.Failed != 0 || len(res.Kept) != 1 || !slices.Equal(res.Kept[0].Databases, []string{"guest"}) {
				t.Fatalf("want pg kept for guest, got %+v", res)
			}
			if _, err := s.dbs.Get(1, 5); err != nil {
				t.Errorf("the instance must survive: %v", err)
			}
			left, err := s.dbs.ListDatabases(1, 5)
			if err != nil || len(left) != 1 || left[0].Name != "guest" {
				t.Errorf("only the guest must remain, got %+v (%v)", left, err)
			}
		})
	}
}

func TestInstanceTenantsLeavesAnUnsharedInstanceDeletable(t *testing.T) {
	s, db := uninstallService(t)
	rec := &models.TemplateInstall{CreatedAt: installedAt}
	pg := &models.DatabaseInstance{ID: 5, WorkspaceID: 1, Name: "pg", Engine: models.DBEnginePostgres}
	// libSQL's implicit row can appear after the install record.
	sqld := &models.DatabaseInstance{ID: 6, WorkspaceID: 1, Name: "sqld", Engine: models.DBEngineLibSQL}
	mustCreate(t, db, pg, sqld,
		&models.Database{WorkspaceID: 1, InstanceID: 5, Name: "own", CreatedAt: installedAt.Add(-time.Minute)},
		&models.Database{WorkspaceID: 1, InstanceID: 6, Name: "main", CreatedAt: installedAt.Add(time.Minute)})
	for _, inst := range []*models.DatabaseInstance{pg, sqld} {
		own, kept, err := s.instanceTenants(inst, rec)
		if err != nil || kept != nil || len(own) != 1 {
			t.Errorf("%s: own=%+v kept=%+v err=%v", inst.Name, own, kept, err)
		}
	}
}

func TestUninstallUnlinksRedisWithoutDroppingTheDatabaseSharingItsID(t *testing.T) {
	s, db := uninstallService(t)
	mustCreate(t, db,
		&models.DatabaseInstance{ID: 7, WorkspaceID: 1, Name: "cache", Engine: models.DBEngineRedis, Status: models.DBStatusStopped},
		&models.DatabaseInstance{ID: 8, WorkspaceID: 1, Name: "pg", Engine: models.DBEnginePostgres, Status: models.DBStatusStopped},
		&models.Database{ID: 7, WorkspaceID: 1, InstanceID: 8, Name: "unrelated"},
		&models.DatabaseInstanceLink{WorkspaceID: 1, InstanceID: 7, ApplicationID: 10},
		&models.DatabaseInstanceLink{WorkspaceID: 1, InstanceID: 7, ApplicationID: 11})
	rec := &models.TemplateInstall{ID: 3, WorkspaceID: 1, AppIDs: []uint{10}, DatabaseIDs: []uint{7}, CreatedAt: installedAt}
	res := &UninstallResult{}
	s.releaseDatabases(context.Background(), rec, res)

	if _, err := s.dbs.GetDatabase(1, 7); err != nil {
		t.Errorf("the unrelated database must survive: %v", err)
	}
	links, err := s.dbs.ListInstanceLinks(7)
	if err != nil || len(links) != 1 || links[0].ApplicationID != 11 {
		t.Errorf("only the other app's link must remain, got %+v (%v)", links, err)
	}
}
