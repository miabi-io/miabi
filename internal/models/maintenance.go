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

type MaintenanceLevel string

const (
	MaintenanceReadOnly MaintenanceLevel = "read_only"
	MaintenanceFull     MaintenanceLevel = "full"
)

func (l MaintenanceLevel) Valid() bool { return l == MaintenanceReadOnly || l == MaintenanceFull }

type MaintenanceSource string

const (
	MaintenanceSourceConsole MaintenanceSource = "console"
	MaintenanceSourceEnv     MaintenanceSource = "env"
	MaintenanceSourceUpgrade MaintenanceSource = "upgrade"
	MaintenanceSourceCLI     MaintenanceSource = "cli"
	// MaintenanceSourceSetting marks the window converted from the retired maintenance_mode setting.
	MaintenanceSourceSetting MaintenanceSource = "setting"
)

type MaintenanceStatus string

const (
	MaintenanceUpcoming MaintenanceStatus = "upcoming"
	MaintenanceActive   MaintenanceStatus = "active"
	MaintenanceEnded    MaintenanceStatus = "ended"
)

// MaintenanceWindow is one maintenance period; whether the platform is in maintenance is derived from these rows.
type MaintenanceWindow struct {
	ID      uint             `json:"id" gorm:"primaryKey"`
	Level   MaintenanceLevel `json:"level" gorm:"not null"`
	Message string           `json:"message"`
	// Reason is for admins only; users see Message.
	Reason string            `json:"reason"`
	Source MaintenanceSource `json:"source" gorm:"not null;default:console"`

	StartsAt time.Time  `json:"starts_at" gorm:"not null;index"`
	EndsAt   *time.Time `json:"ends_at,omitempty"`
	EndedAt  *time.Time `json:"ended_at,omitempty" gorm:"index"`

	PauseWork     bool     `json:"pause_work" gorm:"not null;default:false"`
	NoticeMinutes int      `json:"notice_minutes" gorm:"not null;default:0"`
	AllowIPs      []string `json:"allow_ips,omitempty" gorm:"serializer:json"`

	// Push webhooks received while work was paused; their syncs run when the window ends.
	HeldSyncs []uint `json:"-" gorm:"serializer:json"`
	Cancelled bool   `json:"cancelled" gorm:"not null;default:false"`
	// Started records that the start side effects ran, so a scheduled window fires them once.
	Started bool `json:"-" gorm:"not null;default:false"`
	// AnnouncementID is the Enterprise notice published for this window, retracted with it.
	AnnouncementID *uint `json:"-"`

	CreatedBy     uint   `json:"created_by"`
	CreatedByName string `json:"created_by_name"`
	EndedBy       *uint  `json:"ended_by,omitempty"`
	EndedByName   string `json:"ended_by_name,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	Status MaintenanceStatus `json:"status" gorm:"-"`
}

func (w *MaintenanceWindow) State(now time.Time) MaintenanceStatus {
	switch {
	case w.EndedAt != nil, w.EndsAt != nil && !w.EndsAt.After(now):
		return MaintenanceEnded
	case w.StartsAt.After(now):
		return MaintenanceUpcoming
	default:
		return MaintenanceActive
	}
}

// NoticeFrom is when users start seeing the advance notice; the zero time when the window gives none.
func (w *MaintenanceWindow) NoticeFrom() time.Time {
	if w.NoticeMinutes <= 0 {
		return time.Time{}
	}
	return w.StartsAt.Add(-time.Duration(w.NoticeMinutes) * time.Minute)
}
