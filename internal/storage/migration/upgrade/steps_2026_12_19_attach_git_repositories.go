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
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/crypto"
	"github.com/miabi-io/miabi/internal/slug"
	"gorm.io/gorm"
)

type gitAppRow struct {
	ID              uint
	WorkspaceID     uint
	Name            string
	GitRepo         string
	GitRepositoryID *uint
}

type gitRepoRow struct {
	ID        uint
	Name      string
	URL       string
	AuthType  string
	Username  string
	Secret    string
	SecretRef string
}

// Mirrors gitrepo.FindOrCreateByURL on raw rows, so the step never depends on the service's wiring.
func attachGitRepositoriesStep(ctx context.Context, db *gorm.DB) error {
	m := db.Migrator()
	if !m.HasTable("applications") || !m.HasTable("git_repositories") || !m.HasColumn("applications", "git_repository_id") {
		return nil
	}
	db = db.WithContext(ctx)
	var apps []gitAppRow
	if err := db.Raw(`SELECT id, workspace_id, name, git_repo, git_repository_id FROM applications
		WHERE source_type = ? AND git_repo <> '' ORDER BY id`, string(models.AppSourceGit)).
		Scan(&apps).Error; err != nil {
		return err
	}
	attached, created := 0, 0
	for _, a := range apps {
		// An app could name a repository only for its credential and clone another URL with it; that credential moves too.
		var credential *gitRepoRow
		if a.GitRepositoryID != nil {
			var cur gitRepoRow
			if err := db.Raw(`SELECT id, name, url, auth_type, username, secret, secret_ref FROM git_repositories WHERE id = ?`,
				*a.GitRepositoryID).Scan(&cur).Error; err != nil {
				return err
			}
			if cur.ID != 0 && models.GitURLKey(cur.URL) == models.GitURLKey(a.GitRepo) {
				continue
			}
			if cur.ID != 0 {
				credential = &cur
			}
		}
		id, isNew, err := attachOne(db, a, credential)
		if err != nil {
			// One bad URL must not block the boot; the app's next save resolves it through the service.
			logger.Warn("upgrade: could not attach an app to a git repository", "app", a.ID, "error", err)
			continue
		}
		if err := db.Exec(`UPDATE applications SET git_repository_id = ?, git_repo = (SELECT url FROM git_repositories WHERE id = ?) WHERE id = ?`,
			id, id, a.ID).Error; err != nil {
			return err
		}
		attached++
		if isNew {
			created++
		}
	}
	if attached > 0 {
		logger.Info("upgrade: attached git apps to repositories", "apps", attached, "repositories_created", created)
	}
	return nil
}

func attachOne(db *gorm.DB, a gitAppRow, credential *gitRepoRow) (uint, bool, error) {
	clean, user, password := models.StripGitCredentials(a.GitRepo)
	key := models.GitURLKey(clean)
	if key == "" {
		return 0, false, fmt.Errorf("unreadable URL")
	}
	var repos []gitRepoRow
	if err := db.Raw(`SELECT id, name, url, secret, secret_ref FROM git_repositories WHERE workspace_id = ? ORDER BY id`, a.WorkspaceID).
		Scan(&repos).Error; err != nil {
		return 0, false, err
	}
	enc := ""
	if password != "" {
		var err error
		if enc, err = crypto.EncryptWS(a.WorkspaceID, password); err != nil {
			return 0, false, err
		}
	}
	auth, secretRef := models.GitAuthToken, ""
	if strings.HasPrefix(key, "ssh://") {
		auth = models.GitAuthSSH
	}
	if enc == "" && credential != nil && (credential.Secret != "" || credential.SecretRef != "") {
		auth, user, enc, secretRef = models.GitAuthType(credential.AuthType), credential.Username, credential.Secret, credential.SecretRef
	}
	for _, r := range repos {
		if models.GitURLKey(r.URL) != key {
			continue
		}
		if (enc != "" || secretRef != "") && r.Secret == "" && r.SecretRef == "" {
			if err := db.Exec(`UPDATE git_repositories SET secret = ?, secret_ref = ?, username = ?, auth_type = ? WHERE id = ?`,
				enc, secretRef, user, string(auth), r.ID).Error; err != nil {
				return 0, false, err
			}
		}
		return r.ID, false, nil
	}
	taken := map[string]bool{}
	for _, r := range repos {
		taken[r.Name] = true
	}
	base := slug.Make(models.GitURLName(clean), "repository")
	name := base
	for i := 2; taken[name]; i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	url := strings.TrimRight(clean, "/")
	if !strings.HasSuffix(strings.ToLower(url), ".git") {
		url += ".git"
	}
	meta, _ := json.Marshal(map[string]string{
		models.MetaManagedBy: models.ManagedByApplication, models.MetaCreatedFor: a.Name,
	})
	now := time.Now().UTC()
	if err := db.Exec(`INSERT INTO git_repositories
		(workspace_id, name, display_name, url, auth_type, username, secret, secret_ref, metadata, connection_status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.WorkspaceID, name, models.GitURLDisplayName(clean), url, string(auth), user, enc, secretRef, string(meta),
		string(models.GitConnectionUnknown), now, now).Error; err != nil {
		return 0, false, err
	}
	var id uint
	if err := db.Raw(`SELECT id FROM git_repositories WHERE workspace_id = ? AND name = ?`, a.WorkspaceID, name).Scan(&id).Error; err != nil {
		return 0, false, err
	}
	return id, true, nil
}

func init() {
	steps = append(steps, Step{
		Name:    "attach_git_apps_to_repositories",
		Version: "1.10.36",
		Run:     attachGitRepositoriesStep,
	})
}
