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
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/gorm"
)

type GitRepoRepository struct {
	db *gorm.DB
}

func NewGitRepoRepository(db *gorm.DB) *GitRepoRepository { return &GitRepoRepository{db: db} }

func (r *GitRepoRepository) Create(g *models.GitRepository) error { return r.db.Create(g).Error }
func (r *GitRepoRepository) Update(g *models.GitRepository) error { return r.db.Save(g).Error }

// A targeted update: the caller's struct may be stripped of its secret, and Save would write that back.
func (r *GitRepoRepository) SetConnection(id uint, status models.GitConnectionStatus, reason string, at time.Time) error {
	return r.db.Model(&models.GitRepository{}).Where("id = ?", id).
		Updates(map[string]any{
			"connection_status":     status,
			"connection_error":      reason,
			"connection_checked_at": at,
		}).Error
}
func (r *GitRepoRepository) Delete(id uint) error {
	return r.db.Delete(&models.GitRepository{}, id).Error
}

func (r *GitRepoRepository) FindInWorkspace(workspaceID, id uint) (*models.GitRepository, error) {
	var g models.GitRepository
	if err := r.db.Where("id = ? AND workspace_id = ?", id, workspaceID).First(&g).Error; err != nil {
		return nil, err
	}
	return &g, nil
}

func (r *GitRepoRepository) ListByWorkspace(workspaceID uint) ([]models.GitRepository, error) {
	var repos []models.GitRepository
	err := r.db.Where("workspace_id = ?", workspaceID).Order("created_at DESC").Find(&repos).Error
	return repos, err
}

// Names are immutable, which makes them safe for other resources to reference.
func (r *GitRepoRepository) FindByName(workspaceID uint, name string) (*models.GitRepository, error) {
	var g models.GitRepository
	if err := r.db.Where("workspace_id = ? AND name = ?", workspaceID, name).First(&g).Error; err != nil {
		return nil, err
	}
	return &g, nil
}

func (r *GitRepoRepository) ExistsByName(workspaceID uint, name string) (bool, error) {
	var count int64
	err := r.db.Model(&models.GitRepository{}).
		Where("workspace_id = ? AND name = ?", workspaceID, name).Count(&count).Error
	return count > 0, err
}

// UsersByWorkspace maps each repository id to the apps, GitOps projects and pipelines that clone it.
func (r *GitRepoRepository) UsersByWorkspace(workspaceID uint) (map[uint][]models.GitRepositoryUser, error) {
	out := map[uint][]models.GitRepositoryUser{}
	type row struct {
		ID              uint
		Name            string
		GitRepositoryID uint
	}
	for _, q := range []struct {
		kind  string
		model any
	}{
		{"application", &models.Application{}},
		{"gitsource", &models.GitSource{}},
		{"pipeline", &models.PipelineDefinition{}},
	} {
		var rows []row
		if err := r.db.Model(q.model).Select("id, name, git_repository_id").
			Where("workspace_id = ? AND git_repository_id IS NOT NULL", workspaceID).
			Order("name").Scan(&rows).Error; err != nil {
			return nil, err
		}
		for _, x := range rows {
			out[x.GitRepositoryID] = append(out[x.GitRepositoryID], models.GitRepositoryUser{Kind: q.kind, ID: x.ID, Name: x.Name})
		}
	}
	return out, nil
}

// SyncAppURLs keeps the apps' copy of a repository's URL, which lists and searches read, equal to the repository's.
func (r *GitRepoRepository) SyncAppURLs(repositoryID uint, url string) error {
	return r.db.Model(&models.Application{}).Where("git_repository_id = ?", repositoryID).Update("git_repo", url).Error
}
