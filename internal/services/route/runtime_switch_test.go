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

package route

import (
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Pointing at the service before it runs is a 502 for the whole deploy, since nothing answers its name yet.
func TestBackendsFollowTheActiveReleaseDuringARuntimeSwitch(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"CREATE TABLE app_replicas (id INTEGER PRIMARY KEY, application_id INTEGER, deployment_id INTEGER, canary BOOL, slot INTEGER, alias TEXT, desired_state TEXT, state TEXT, server_id INTEGER, container_id TEXT)",
		"CREATE TABLE releases (id INTEGER PRIMARY KEY, application_id INTEGER, deployment_id INTEGER, version INTEGER, active BOOL, replicated BOOL, runtime_kind TEXT)",
		"INSERT INTO releases VALUES (1, 1, 1, 1, 1, 1, 'container')",
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i, alias := range []string{"mb-app-x-1-r1", "mb-app-x-1-r2"} {
		if err := db.Exec("INSERT INTO app_replicas VALUES (?, 1, 1, 0, ?, ?, ?, ?, 1, 'c')", i+1, i, alias,
			models.ReplicaDesiredRunning, models.ReplicaRunning).Error; err != nil {
			t.Fatal(err)
		}
	}
	s := &Service{releases: repositories.NewReleaseRepository(db)}
	s.SetReplicas(repositories.NewAppReplicaRepository(db))
	app := &models.Application{ID: 1, Alias: "mb-app-x-1", RuntimeKind: models.RuntimeService, Replicas: 2}

	if got := s.backends(app, 80); len(got) != 2 || got[0].Endpoint != "http://mb-app-x-1-r1:80" {
		t.Fatalf("backends = %+v, want the running containers", got)
	}
	if err := db.Exec("UPDATE releases SET replicated = 0, runtime_kind = 'service'").Error; err != nil {
		t.Fatal(err)
	}
	if got := s.backends(app, 80); len(got) != 1 || got[0].Endpoint != "http://mb-app-x-1:80" {
		t.Fatalf("backends = %+v, want the service", got)
	}
}
