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

package models

import "time"

// Pin kinds are path segments and enum values, so they stay lowercase words.
const (
	PinApplication = "application"
	PinDatabase    = "database"
	PinVolume      = "volume"
	PinStack       = "stack"
)

// UserPin keeps a resource at the top of one user's lists; it is a view preference, never desired state.
type UserPin struct {
	ID          uint      `json:"-" gorm:"primaryKey"`
	UserID      uint      `json:"-" gorm:"uniqueIndex:idx_user_pin,priority:1;not null"`
	WorkspaceID uint      `json:"-" gorm:"uniqueIndex:idx_user_pin,priority:2;index;not null"`
	Kind        string    `json:"kind" gorm:"uniqueIndex:idx_user_pin,priority:3;size:20;not null"`
	ResourceID  uint      `json:"resource_id" gorm:"uniqueIndex:idx_user_pin,priority:4;not null"`
	CreatedAt   time.Time `json:"created_at"`
	Name        string    `json:"name" gorm:"-"`
	DisplayName string    `json:"display_name,omitempty" gorm:"-"`
}
