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

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type UserPinRepository struct {
	db *gorm.DB
}

func NewUserPinRepository(db *gorm.DB) *UserPinRepository { return &UserPinRepository{db: db} }

var pinModels = map[string]any{
	models.PinApplication: &models.Application{},
	models.PinDatabase:    &models.DatabaseInstance{},
	models.PinVolume:      &models.Volume{},
	models.PinStack:       &models.Stack{},
}

// ResourceExists checks the resource is live and in the workspace, so a pin never points across tenants.
func (r *UserPinRepository) ResourceExists(workspaceID uint, kind string, id uint) (bool, error) {
	m, ok := pinModels[kind]
	if !ok {
		return false, nil
	}
	var n int64
	err := r.db.Model(m).Where("workspace_id = ? AND id = ?", workspaceID, id).Count(&n).Error
	return n > 0, err
}

const MaxPinsPerWorkspace = 10

var ErrPinLimit = errors.New("pin limit reached")

// Pin is idempotent: re-pinning an already pinned resource succeeds even at the limit.
func (r *UserPinRepository) Pin(p *models.UserPin) error {
	var pins []models.UserPin
	if err := r.db.Where("user_id = ? AND workspace_id = ?", p.UserID, p.WorkspaceID).Find(&pins).Error; err != nil {
		return err
	}
	for _, e := range pins {
		if e.Kind == p.Kind && e.ResourceID == p.ResourceID {
			return nil
		}
	}
	if len(pins) >= MaxPinsPerWorkspace {
		live, err := r.List(p.UserID, p.WorkspaceID)
		if err != nil {
			return err
		}
		if len(live) >= MaxPinsPerWorkspace {
			return ErrPinLimit
		}
	}
	return r.db.Clauses(clause.OnConflict{DoNothing: true}).Create(p).Error
}

func (r *UserPinRepository) Unpin(userID, workspaceID uint, kind string, id uint) error {
	return r.db.Where("user_id = ? AND workspace_id = ? AND kind = ? AND resource_id = ?", userID, workspaceID, kind, id).
		Delete(&models.UserPin{}).Error
}

// List drops pins whose resource is gone, so deletes need no hook of their own.
func (r *UserPinRepository) List(userID, workspaceID uint) ([]models.UserPin, error) {
	var pins []models.UserPin
	if err := r.db.Where("user_id = ? AND workspace_id = ?", userID, workspaceID).Order("created_at ASC").Find(&pins).Error; err != nil {
		return nil, err
	}
	byKind := map[string][]uint{}
	for _, p := range pins {
		byKind[p.Kind] = append(byKind[p.Kind], p.ResourceID)
	}
	type label struct {
		ID          uint
		Name        string
		DisplayName string
	}
	alive := map[string]map[uint]label{}
	for kind, ids := range byKind {
		alive[kind] = map[uint]label{}
		m, ok := pinModels[kind]
		if !ok {
			continue
		}
		var found []label
		if err := r.db.Model(m).Select("id, name, display_name").Where("workspace_id = ? AND id IN ?", workspaceID, ids).Scan(&found).Error; err != nil {
			return nil, err
		}
		for _, l := range found {
			alive[kind][l.ID] = l
		}
	}
	out := pins[:0]
	var stale []uint
	for _, p := range pins {
		if l, ok := alive[p.Kind][p.ResourceID]; ok {
			p.Name, p.DisplayName = l.Name, l.DisplayName
			out = append(out, p)
		} else {
			stale = append(stale, p.ID)
		}
	}
	if len(stale) > 0 {
		r.db.Delete(&models.UserPin{}, stale)
	}
	return out, nil
}
