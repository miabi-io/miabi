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
	"fmt"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Stand-in tables because real models carry Postgres defaults; every cascaded table must exist or its DELETE errors.
var wsScoped = []string{
	"applications", "database_instances", "database_instance_links", "volumes", "domains", "stacks",
	"pipeline_runs", "pipeline_definitions", "images", "port_bindings", "jobs", "cron_jobs", "job_definitions",
	"backup_schedules", "volume_backup_schedules", "webhooks", "webhook_deliveries", "environments",
	"release_approvals", "template_sources", "template_installs", "routes", "certificates",
	"dns_providers", "registries", "git_repositories", "git_sources", "networks",
	"secrets", "middlewares", "notification_channels", "workspace_keys", "workspace_sealing_keys",
	"workspace_backup_settings", "workspace_members", "workspace_invitations", "version_policies", "app_replicas",
}

// child table -> FK column and the parent table whose IDs it references.
var wsChildren = map[string][2]string{
	"app_env_vars":        {"application_id", "applications"},
	"app_ports":           {"application_id", "applications"},
	"deployments":         {"application_id", "applications"},
	"releases":            {"application_id", "applications"},
	"app_events":          {"application_id", "applications"},
	"metric_samples":      {"application_id", "applications"},
	"databases":           {"instance_id", "database_instances"},
	"volume_backups":      {"volume_id", "volumes"},
	"dns_records":         {"domain_id", "domains"},
	"pipeline_step_runs":  {"pipeline_run_id", "pipeline_runs"},
	"stack_env_vars":      {"stack_id", "stacks"},
	"version_allocations": {"policy_id", "version_policies"},
	// Templates have no workspace_id — they hang off a (workspace-owned) source.
	"templates": {"source_id", "template_sources"},
}

func newWorkspaceCascadeDB(t *testing.T) *WorkspaceRepository {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	exec := func(sql string) {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatalf("exec %q: %v", sql, err)
		}
	}
	exec("CREATE TABLE workspaces (id INTEGER PRIMARY KEY)")
	for _, tbl := range wsScoped {
		exec(fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, workspace_id INTEGER)", tbl))
	}
	for tbl, fk := range wsChildren {
		exec(fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, %s INTEGER)", tbl, fk[0]))
	}
	// backups hangs off a logical database (databases.id), not the instance.
	exec("CREATE TABLE backups (id INTEGER PRIMARY KEY, database_id INTEGER)")
	exec("CREATE TABLE application_networks (application_id INTEGER, network_id INTEGER)")
	exec("CREATE TABLE database_instance_networks (database_instance_id INTEGER, network_id INTEGER)")
	exec("DROP TABLE template_installs")
	exec("CREATE TABLE template_installs (id INTEGER PRIMARY KEY, workspace_id INTEGER, template_name TEXT, source TEXT, version TEXT)")
	exec(`CREATE TABLE template_install_events (id INTEGER PRIMARY KEY, occurred_at DATETIME, install_id INTEGER, workspace_id INTEGER,
		template_name TEXT, source TEXT, version TEXT, from_version TEXT, action TEXT, reason TEXT, error TEXT)`)
	if err := db.AutoMigrate(&models.User{}, &models.APIKey{}); err != nil {
		t.Fatal(err)
	}
	return NewWorkspaceRepository(db)
}

// workspace*1000 is the id base so ids never collide across workspaces.
func seedWorkspace(t *testing.T, db *gorm.DB, ws uint) {
	t.Helper()
	base := int(ws) * 1000
	ins := func(sql string, args ...any) {
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	ins("INSERT INTO workspaces (id) VALUES (?)", ws)
	for _, tbl := range wsScoped {
		ins(fmt.Sprintf("INSERT INTO %s (id, workspace_id) VALUES (?, ?)", tbl), base, ws)
	}
	// Children point at this workspace's parent rows (all seeded at id=base).
	for tbl, fk := range wsChildren {
		ins(fmt.Sprintf("INSERT INTO %s (id, %s) VALUES (?, ?)", tbl, fk[0]), base, base)
	}
	// A logical database was seeded above with id=base; its backup references it.
	ins("INSERT INTO backups (id, database_id) VALUES (?, ?)", base, base)
	ins("INSERT INTO application_networks (application_id, network_id) VALUES (?, ?)", base, base)
	ins("INSERT INTO database_instance_networks (database_instance_id, network_id) VALUES (?, ?)", base, base)
}

func countRows(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Table(table).Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestWorkspaceDeleteCascade(t *testing.T) {
	repo := newWorkspaceCascadeDB(t)
	seedWorkspace(t, repo.db, 1) // target
	seedWorkspace(t, repo.db, 2) // bystander

	if err := repo.Delete(1); err != nil {
		t.Fatalf("Delete(1): %v", err)
	}
	var events []models.TemplateInstallEvent
	if err := repo.db.Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].WorkspaceID != 1 || events[0].Action != models.TemplateUninstalled || events[0].Reason != models.UninstallWorkspaceDelete {
		t.Errorf("workspace deletion should leave one uninstalled event, got %+v", events)
	}

	allTables := append([]string{"workspaces", "backups", "application_networks", "database_instance_networks"}, wsScoped...)
	for tbl := range wsChildren {
		allTables = append(allTables, tbl)
	}
	for _, tbl := range allTables {
		if n := countRows(t, repo.db, tbl); n != 1 {
			// Workspace 1 gone, workspace 2 intact -> exactly one row remains.
			t.Errorf("%s: got %d rows after delete, want 1 (bystander only)", tbl, n)
		}
	}
}

func TestWorkspaceDeleteRetiresServiceAccounts(t *testing.T) {
	repo := newWorkspaceCascadeDB(t)
	if err := repo.db.Exec("ALTER TABLE workspace_members ADD COLUMN user_id INTEGER").Error; err != nil {
		t.Fatal(err)
	}
	seedWorkspace(t, repo.db, 1)
	seedWorkspace(t, repo.db, 2)

	ws1, ws2 := uint(1), uint(2)
	users := []models.User{
		{ID: 1, Username: "sa-one", Kind: models.UserKindService, ServiceWorkspaceID: &ws1},
		{ID: 2, Username: "sa-two", Kind: models.UserKindService, ServiceWorkspaceID: &ws2},
		{ID: 3, Username: "billing", Kind: models.UserKindService},
		{ID: 4, Username: "person", Kind: models.UserKindHuman},
	}
	for i := range users {
		u := &users[i]
		u.Email, u.PasswordHash, u.Active = u.Username+"@example.com", "!", true
		if err := repo.db.Create(u).Error; err != nil {
			t.Fatal(err)
		}
		if err := repo.db.Create(&models.APIKey{ID: u.ID, UserID: u.ID, Name: "k", KeyHash: u.Username, KeyPrefix: u.Username}).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := repo.Delete(1); err != nil {
		t.Fatalf("Delete(1): %v", err)
	}
	for _, want := range users {
		retired := want.ID == 1
		var u models.User
		if err := repo.db.First(&u, want.ID).Error; err != nil {
			t.Fatalf("%s: the row should be kept: %v", want.Username, err)
		}
		if u.Active == retired {
			t.Errorf("%s: active = %v, want %v", want.Username, u.Active, !retired)
		}
		var k models.APIKey
		if err := repo.db.First(&k, want.ID).Error; err != nil {
			t.Fatal(err)
		}
		if k.Revoked != retired {
			t.Errorf("%s: key revoked = %v, want %v", want.Username, k.Revoked, retired)
		}
	}
}
