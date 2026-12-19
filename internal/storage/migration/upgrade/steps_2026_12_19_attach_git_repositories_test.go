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
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/services/crypto"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestAttachGitRepositoriesStep(t *testing.T) {
	crypto.Init("test-master-key-for-attach-git-repos")
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := attachGitRepositoriesStep(context.Background(), db); err != nil {
		t.Fatalf("without the tables: %v", err)
	}
	for _, q := range []string{
		`CREATE TABLE git_repositories (id INTEGER PRIMARY KEY, workspace_id INTEGER NOT NULL, name TEXT NOT NULL, display_name TEXT,
			url TEXT NOT NULL, auth_type TEXT, username TEXT, secret TEXT NOT NULL DEFAULT '', secret_ref TEXT, metadata TEXT, annotations TEXT,
			connection_status TEXT, connection_error TEXT, connection_checked_at DATETIME, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE applications (id INTEGER PRIMARY KEY, workspace_id INTEGER, name TEXT, source_type TEXT, git_repo TEXT, git_repository_id INTEGER)`,
		`INSERT INTO git_repositories (workspace_id, name, url, auth_type) VALUES (1, 'acme-web', 'https://github.com/acme/web.git', 'token')`,
		`INSERT INTO git_repositories (workspace_id, name, url, auth_type, username, secret_ref) VALUES (1, 'gh-token', 'https://github.com/acme/web.git', 'token', 'ci', 'github-pat')`,
		`INSERT INTO applications (workspace_id, name, source_type, git_repo, git_repository_id) VALUES
			(1, 'web', 'git', 'https://github.com/acme/web', NULL),
			(1, 'api', 'git', 'https://bot:tok@github.com/acme/api', NULL),
			(1, 'api2', 'git', 'https://github.com/acme/api.git', NULL),
			(2, 'web', 'git', 'https://github.com/acme/web', NULL),
			(1, 'img', 'image', '', NULL),
			(1, 'pinned', 'git', 'https://github.com/acme/web.git', 1),
			(1, 'override', 'git', 'https://github.com/acme/private', 2)`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := attachGitRepositoriesStep(context.Background(), db); err != nil {
			t.Fatal(err)
		}
	}

	var apps []struct {
		Name            string
		WorkspaceID     uint
		GitRepo         string
		GitRepositoryID *uint
	}
	db.Raw(`SELECT name, workspace_id, git_repo, git_repository_id FROM applications ORDER BY id`).Scan(&apps)
	var repos []struct {
		ID          uint
		WorkspaceID uint
		Name        string
		URL         string
		Username    string
		Secret      string
		SecretRef   string
		Metadata    string
	}
	db.Raw(`SELECT id, workspace_id, name, url, username, secret, secret_ref, metadata FROM git_repositories ORDER BY id`).Scan(&repos)
	if len(repos) != 5 {
		t.Fatalf("repositories = %+v, want the two seeded plus api, workspace 2's web and private", repos)
	}
	byID := map[uint]int{}
	for i, r := range repos {
		byID[r.ID] = i
	}
	if *apps[0].GitRepositoryID != 1 || apps[0].GitRepo != "https://github.com/acme/web.git" {
		t.Errorf("web = %+v, want the existing acme-web", apps[0])
	}
	api := repos[byID[*apps[1].GitRepositoryID]]
	if api.Name != "acme-api" || api.URL != "https://github.com/acme/api.git" || api.Username != "bot" ||
		!strings.Contains(api.Metadata, `"miabi.io/managed-by":"application"`) {
		t.Errorf("api repository = %+v", api)
	}
	if plain, err := crypto.Decrypt(api.Secret); err != nil || plain != "tok" {
		t.Errorf("token not moved into the secret: %q %v", plain, err)
	}
	if strings.Contains(apps[1].GitRepo, "tok") {
		t.Errorf("the app still holds the token: %q", apps[1].GitRepo)
	}
	if *apps[2].GitRepositoryID != *apps[1].GitRepositoryID {
		t.Error("api2 did not share api's repository")
	}
	if w2 := repos[byID[*apps[3].GitRepositoryID]]; w2.WorkspaceID != 2 {
		t.Errorf("workspace 2's app attached to %+v", w2)
	}
	if apps[4].GitRepositoryID != nil || *apps[5].GitRepositoryID != 1 {
		t.Errorf("image or already-attached apps changed: %+v %+v", apps[4], apps[5])
	}
	private := repos[byID[*apps[6].GitRepositoryID]]
	if private.URL != "https://github.com/acme/private.git" || private.SecretRef != "github-pat" || private.Username != "ci" {
		t.Errorf("the override app's repository = %+v, want its URL with gh-token's credential", private)
	}
}
