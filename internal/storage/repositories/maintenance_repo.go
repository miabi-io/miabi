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

type MaintenanceRepository struct {
	db *gorm.DB
}

func NewMaintenanceRepository(db *gorm.DB) *MaintenanceRepository {
	return &MaintenanceRepository{db: db}
}

func (r *MaintenanceRepository) Create(w *models.MaintenanceWindow) error {
	return r.db.Create(w).Error
}

func (r *MaintenanceRepository) Save(w *models.MaintenanceWindow) error {
	return r.db.Save(w).Error
}

func (r *MaintenanceRepository) Delete(id uint) error {
	return r.db.Delete(&models.MaintenanceWindow{}, id).Error
}

func (r *MaintenanceRepository) FindByID(id uint) (*models.MaintenanceWindow, error) {
	var w models.MaintenanceWindow
	if err := r.db.First(&w, id).Error; err != nil {
		return nil, err
	}
	return &w, nil
}

// Open lists every window not yet ended, active or upcoming, earliest first.
func (r *MaintenanceRepository) Open() ([]models.MaintenanceWindow, error) {
	var out []models.MaintenanceWindow
	err := r.db.Where("ended_at IS NULL").Order("starts_at ASC, id ASC").Find(&out).Error
	return out, err
}

func (r *MaintenanceRepository) History(offset, limit int) ([]models.MaintenanceWindow, int64, error) {
	var total int64
	q := r.db.Model(&models.MaintenanceWindow{}).Where("ended_at IS NOT NULL")
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []models.MaintenanceWindow
	err := q.Order("ended_at DESC, id DESC").Offset(offset).Limit(limit).Find(&out).Error
	return out, total, err
}

func (r *MaintenanceRepository) EndDue(now time.Time) ([]models.MaintenanceWindow, error) {
	var due []models.MaintenanceWindow
	if err := r.db.Where("ended_at IS NULL AND ends_at IS NOT NULL AND ends_at <= ?", now).Find(&due).Error; err != nil {
		return nil, err
	}
	for i := range due {
		end := *due[i].EndsAt
		due[i].EndedAt = &end
		if err := r.db.Model(&models.MaintenanceWindow{}).Where("id = ? AND ended_at IS NULL", due[i].ID).
			Update("ended_at", end).Error; err != nil {
			return nil, err
		}
	}
	return due, nil
}

func (r *MaintenanceRepository) EndedWithHeldSyncs() ([]models.MaintenanceWindow, error) {
	var out []models.MaintenanceWindow
	err := r.db.Where("ended_at IS NOT NULL AND held_syncs IS NOT NULL AND held_syncs NOT IN ?", []string{"", "null", "[]"}).Find(&out).Error
	return out, err
}
