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
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newJobDB(t *testing.T) *JobRepository {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	// The models' DDL, with the Postgres-only gen_random_uuid() uid default dropped; the default true columns are the point.
	for _, ddl := range []string{
		"CREATE TABLE cron_jobs (uid text, id integer PRIMARY KEY AUTOINCREMENT, workspace_id integer NOT NULL, application_id integer NOT NULL, name text NOT NULL, display_name text, schedule text NOT NULL, command text, entrypoint text, timeout_secs integer NOT NULL DEFAULT 0, image text, registry_id integer, run_as_user text, env text, inherit_env numeric NOT NULL DEFAULT true, pinned_server_id integer NOT NULL DEFAULT 0, enabled numeric NOT NULL DEFAULT true, concurrency_policy text NOT NULL DEFAULT 'allow', history_limit integer NOT NULL DEFAULT 0, metadata text, annotations text, last_run_at datetime, created_at datetime, updated_at datetime)",
		"CREATE TABLE job_definitions (uid text, id integer PRIMARY KEY AUTOINCREMENT, workspace_id integer NOT NULL, application_id integer NOT NULL, name text NOT NULL, command text, entrypoint text, image text, registry_id integer, run_as_user text, timeout_secs integer NOT NULL DEFAULT 0, env text, inherit_env numeric NOT NULL DEFAULT true, pinned_server_id integer NOT NULL DEFAULT 0, run_policy text NOT NULL DEFAULT 'onChange', wait_for_deploy numeric NOT NULL DEFAULT true, history_limit integer NOT NULL DEFAULT 0, backoff_limit integer NOT NULL DEFAULT 0, spec_hash text, last_release_id integer, last_job_id integer, metadata text, annotations text, created_at datetime, updated_at datetime)",
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return NewJobRepository(db)
}

func TestCreateCronJobKeepsFalseOverColumnDefault(t *testing.T) {
	r := newJobDB(t)
	for _, enabled := range []bool{false, true} {
		cj := &models.CronJob{WorkspaceID: 1, ApplicationID: 1, Schedule: "0 3 * * *", Enabled: enabled}
		cj.Name = map[bool]string{false: "paused", true: "active"}[enabled]
		if err := r.CreateCronJob(cj); err != nil {
			t.Fatalf("create: %v", err)
		}
		if cj.Enabled != enabled {
			t.Errorf("%s: struct enabled = %v after create, want %v", cj.Name, cj.Enabled, enabled)
		}
		got, err := r.FindCronJobInWorkspace(1, cj.ID)
		if err != nil {
			t.Fatalf("find: %v", err)
		}
		if got.Enabled != enabled {
			t.Errorf("%s: stored enabled = %v, want %v", cj.Name, got.Enabled, enabled)
		}
	}
}

func TestCreateJobDefinitionKeepsWaitForDeployFalse(t *testing.T) {
	r := newJobDB(t)
	d := &models.JobDefinition{WorkspaceID: 1, ApplicationID: 1, Name: "seed", RunPolicy: models.JobRunOnChange, WaitForDeploy: false}
	if err := r.CreateJobDefinition(d); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := r.FindJobDefinitionInWorkspace(1, d.ID)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if got.WaitForDeploy || d.WaitForDeploy {
		t.Errorf("wait_for_deploy stored %v (struct %v), want false", got.WaitForDeploy, d.WaitForDeploy)
	}
}
