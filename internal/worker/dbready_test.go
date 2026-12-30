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

package worker

import (
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/models"
)

type dbSourceFake struct {
	instances []models.DatabaseInstance
	databases []models.Database
}

func (f dbSourceFake) ListByWorkspace(uint) ([]models.DatabaseInstance, error) {
	return f.instances, nil
}
func (f dbSourceFake) ListDatabasesByWorkspace(uint) ([]models.Database, error) {
	return f.databases, nil
}

func TestDeployWaitsForTheDatabaseItUses(t *testing.T) {
	now, old := time.Now(), time.Now().Add(-time.Hour)
	appID, otherID := uint(1), uint(2)
	inst := func(s models.DBStatus, updated time.Time) []models.DatabaseInstance {
		return []models.DatabaseInstance{{ID: 7, Name: "pg", Host: "mb-db-x-7", Status: s, UpdatedAt: updated}}
	}
	logical := func(s models.DBStatus, created time.Time, owner *uint) []models.Database {
		return []models.Database{{ID: 1, InstanceID: 7, Name: "shop", Status: s, CreatedAt: created, ApplicationID: owner}}
	}
	uses := []models.AppEnvVar{{Key: "DATABASE_URL", Value: "postgres://u:p@mb-db-x-7:5432/shop"}}
	for _, c := range []struct {
		name  string
		src   dbSourceFake
		env   []models.AppEnvVar
		dep   time.Time
		waits string
	}{
		{"server still starting", dbSourceFake{inst(models.DBStatusProvisioning, now), logical(models.DBStatusProvisioning, now, nil)}, uses, now, "pg"},
		{"server up, user not created", dbSourceFake{inst(models.DBStatusRunning, now), logical(models.DBStatusProvisioning, now, nil)}, uses, now, "shop"},
		{"attached without env", dbSourceFake{inst(models.DBStatusRunning, now), logical(models.DBStatusProvisioning, now, &appID)}, nil, now, "shop"},
		{"ready", dbSourceFake{inst(models.DBStatusRunning, now), logical(models.DBStatusRunning, now, &appID)}, uses, now, ""},
		{"another app's database", dbSourceFake{inst(models.DBStatusProvisioning, now), logical(models.DBStatusProvisioning, now, &otherID)}, nil, now, ""},
		{"creation failed long ago", dbSourceFake{inst(models.DBStatusRunning, now), logical(models.DBStatusProvisioning, old, &appID)}, uses, now, ""},
		{"failed server", dbSourceFake{inst(models.DBStatusFailed, now), nil}, uses, now, ""},
		{"waited long enough", dbSourceFake{inst(models.DBStatusProvisioning, now), nil}, uses, old, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := &DeployHandler{runtimeBuilder: &runtimeBuilder{}}
			h.SetDatabases(c.src)
			app := &models.Application{ID: appID, WorkspaceID: 1, MiabiEnvDisabled: true, EnvVars: c.env}
			if got := h.pendingDatabase(app, &models.Deployment{CreatedAt: c.dep}); got != c.waits {
				t.Errorf("waits for %q, want %q", got, c.waits)
			}
		})
	}
}
