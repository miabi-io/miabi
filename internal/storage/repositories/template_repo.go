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
	"errors"
	"sort"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/gorm"
)

type TemplateRepository struct {
	db *gorm.DB
}

func NewTemplateRepository(db *gorm.DB) *TemplateRepository {
	return &TemplateRepository{db: db}
}

func (r *TemplateRepository) EnsureCustomSource(workspaceID uint) (*models.TemplateSource, error) {
	var src models.TemplateSource
	err := r.db.Where("workspace_id = ? AND type = ?", workspaceID, models.TemplateSourceCustom).First(&src).Error
	if err == nil {
		return &src, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	src = models.TemplateSource{
		WorkspaceID: &workspaceID, Name: "Custom", Type: models.TemplateSourceCustom, SyncStatus: "idle",
	}
	if err := r.db.Create(&src).Error; err != nil {
		return nil, err
	}
	return &src, nil
}

func (r *TemplateRepository) findCustomSource(workspaceID uint) (*models.TemplateSource, error) {
	var src models.TemplateSource
	err := r.db.Where("workspace_id = ? AND type = ?", workspaceID, models.TemplateSourceCustom).First(&src).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &src, err
}

func (r *TemplateRepository) UpsertTemplate(t *models.Template) error {
	var existing models.Template
	err := r.db.Where("source_id = ? AND name = ? AND version = ?", t.SourceID, t.Name, t.Version).First(&existing).Error
	if err == nil {
		t.ID, t.CreatedAt = existing.ID, existing.CreatedAt
		return r.db.Save(t).Error
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return r.db.Create(t).Error
}

// ListCustom returns every custom template version imported into the workspace.
func (r *TemplateRepository) ListCustom(workspaceID uint) ([]models.Template, error) {
	src, err := r.findCustomSource(workspaceID)
	if err != nil || src == nil {
		return nil, err
	}
	var out []models.Template
	err = r.db.Where("source_id = ?", src.ID).Order("name, version DESC").Find(&out).Error
	return out, err
}

// DeleteCustom returns the deleted row count so the caller can tell "not found" (0) from success.
func (r *TemplateRepository) DeleteCustom(workspaceID uint, name string) (int64, error) {
	src, err := r.findCustomSource(workspaceID)
	if err != nil || src == nil {
		return 0, err
	}
	res := r.db.Unscoped().Where("source_id = ? AND name = ?", src.ID, name).Delete(&models.Template{})
	return res.RowsAffected, res.Error
}

// FindCustom returns a custom template by name (empty version = highest).
func (r *TemplateRepository) FindCustom(workspaceID uint, name, version string) (*models.Template, error) {
	src, err := r.findCustomSource(workspaceID)
	if err != nil || src == nil {
		return nil, err
	}
	q := r.db.Where("source_id = ? AND name = ?", src.ID, name)
	if version != "" {
		q = q.Where("version = ?", version)
	}
	var t models.Template
	err = q.Order("version DESC").First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &t, err
}

type TemplateInstallRepository struct {
	db *gorm.DB
}

func NewTemplateInstallRepository(db *gorm.DB) *TemplateInstallRepository {
	return &TemplateInstallRepository{db: db}
}

func (r *TemplateInstallRepository) Create(t *models.TemplateInstall) error {
	return r.db.Create(t).Error
}

func (r *TemplateInstallRepository) ListByWorkspace(workspaceID uint) ([]models.TemplateInstall, error) {
	var out []models.TemplateInstall
	err := r.db.Where("workspace_id = ?", workspaceID).Order("created_at DESC").Find(&out).Error
	return out, err
}

func (r *TemplateInstallRepository) FindInWorkspace(workspaceID, id uint) (*models.TemplateInstall, error) {
	var t models.TemplateInstall
	if err := r.db.Where("id = ? AND workspace_id = ?", id, workspaceID).First(&t).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

func (r *TemplateInstallRepository) Update(t *models.TemplateInstall) error {
	return r.db.Save(t).Error
}

func (r *TemplateInstallRepository) Delete(id uint) error {
	return r.db.Delete(&models.TemplateInstall{}, id).Error
}

func (r *TemplateInstallRepository) RecordEvent(e *models.TemplateInstallEvent) error {
	if e.OccurredAt.IsZero() {
		e.OccurredAt = time.Now().UTC()
	}
	return r.db.Create(e).Error
}

// PruneEvents keeps installed events, because the telemetry install count is cumulative and must never go down.
func (r *TemplateInstallRepository) PruneEvents(before time.Time) (int64, error) {
	res := r.db.Where("occurred_at < ? AND action <> ?", before, models.TemplateInstalled).Delete(&models.TemplateInstallEvent{})
	return res.RowsAffected, res.Error
}

type TemplateUsage struct {
	TemplateName string
	Active       int64
	Installs     int64
}

func (r *TemplateInstallRepository) UsageBySource(sources []string) ([]TemplateUsage, error) {
	type row struct {
		TemplateName string
		N            int64
	}
	var active, installs []row
	if err := r.db.Model(&models.TemplateInstall{}).Select("template_name, COUNT(*) AS n").
		Where("source IN ?", sources).Group("template_name").Scan(&active).Error; err != nil {
		return nil, err
	}
	if err := r.db.Model(&models.TemplateInstallEvent{}).Select("template_name, COUNT(*) AS n").
		Where("source IN ? AND action = ?", sources, models.TemplateInstalled).Group("template_name").Scan(&installs).Error; err != nil {
		return nil, err
	}
	byName := map[string]*TemplateUsage{}
	get := func(name string) *TemplateUsage {
		if u, ok := byName[name]; ok {
			return u
		}
		u := &TemplateUsage{TemplateName: name}
		byName[name] = u
		return u
	}
	for _, a := range active {
		get(a.TemplateName).Active = a.N
	}
	for _, i := range installs {
		get(i.TemplateName).Installs = i.N
	}
	out := make([]TemplateUsage, 0, len(byName))
	for _, u := range byName {
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TemplateName < out[j].TemplateName })
	return out, nil
}

type TemplateEventCount struct {
	TemplateName string
	Action       models.TemplateInstallAction
	N            int64
}

func (r *TemplateInstallRepository) EventCountsSince(since time.Time) ([]TemplateEventCount, error) {
	var out []TemplateEventCount
	err := r.db.Model(&models.TemplateInstallEvent{}).
		Select("template_name, action, COUNT(*) AS n").
		Where("occurred_at >= ?", since).Group("template_name, action").Scan(&out).Error
	return out, err
}

func (r *TemplateInstallRepository) ListAll() ([]models.TemplateInstall, error) {
	var out []models.TemplateInstall
	err := r.db.Order("created_at DESC").Find(&out).Error
	return out, err
}

func (r *TemplateInstallRepository) ListByTemplate(name string) ([]models.TemplateInstall, error) {
	var out []models.TemplateInstall
	err := r.db.Where("template_name = ?", name).Order("created_at DESC").Find(&out).Error
	return out, err
}

// LiveResourceIDs returns the applications and logical databases that still exist, to tell live installs from orphaned ones.
func (r *TemplateInstallRepository) LiveResourceIDs() (apps, dbs map[uint]bool, err error) {
	var appIDs, dbIDs []uint
	if err = r.db.Model(&models.Application{}).Pluck("id", &appIDs).Error; err != nil {
		return nil, nil, err
	}
	if err = r.db.Model(&models.Database{}).Pluck("id", &dbIDs).Error; err != nil {
		return nil, nil, err
	}
	apps, dbs = make(map[uint]bool, len(appIDs)), make(map[uint]bool, len(dbIDs))
	for _, id := range appIDs {
		apps[id] = true
	}
	for _, id := range dbIDs {
		dbs[id] = true
	}
	return apps, dbs, nil
}

func (r *TemplateInstallRepository) EventsForTemplate(name string, since time.Time) ([]models.TemplateInstallEvent, error) {
	var out []models.TemplateInstallEvent
	err := r.db.Where("template_name = ? AND occurred_at >= ?", name, since).Order("occurred_at ASC").Find(&out).Error
	return out, err
}

func (r *TemplateInstallRepository) PageEvents(name string, limit, offset int) ([]models.TemplateInstallEvent, int64, error) {
	q := r.db.Model(&models.TemplateInstallEvent{}).Where("template_name = ?", name)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []models.TemplateInstallEvent
	err := q.Order("occurred_at DESC, id DESC").Limit(limit).Offset(offset).Find(&out).Error
	return out, total, err
}

func (r *TemplateInstallRepository) WorkspaceNames(ids []uint) (map[uint]string, error) {
	out := map[uint]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		ID   uint
		Name string
	}
	if err := r.db.Model(&models.Workspace{}).Select("id, name").Where("id IN ?", ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, w := range rows {
		out[w.ID] = w.Name
	}
	return out, nil
}
