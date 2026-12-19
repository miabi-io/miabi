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

package handlers

import (
	"time"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/config"
	"github.com/miabi-io/miabi/internal/dto"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/maintenance"
)

// AppInfo describes the running application.
type AppInfo struct {
	Name      string `json:"name" example:"Miabi"`
	Version   string `json:"version"`
	CommitID  string `json:"commit_id"`
	BuildDate string `json:"build_date,omitempty"`
	// OpenAPIDocs reports whether the interactive API reference is served at /docs.
	OpenAPIDocs bool `json:"openapi_docs"`
	// Maintenance is the active window, or the next one once its advance notice has begun; it is public so a signed-out console can explain itself.
	Maintenance *MaintenanceNotice `json:"maintenance,omitempty"`
}

// MaintenanceNotice leaves out the reason, the allowlist and who started it: /info is unauthenticated.
type MaintenanceNotice struct {
	Level  models.MaintenanceLevel  `json:"level"`
	Status models.MaintenanceStatus `json:"status"`
	// Message is empty when the admin wrote none, so the console can show its own translated default.
	Message  string     `json:"message"`
	StartsAt time.Time  `json:"starts_at"`
	EndsAt   *time.Time `json:"ends_at,omitempty"`
}

func NewInfo(openAPIDocs bool, maint *maintenance.Service) okapi.HandlerFunc {
	return func(c *okapi.Context) error {
		return c.OK(dto.Response[AppInfo]{
			Success: true,
			Data: AppInfo{
				Name:        "Miabi",
				Version:     config.Version,
				CommitID:    config.CommitID,
				BuildDate:   buildDate(),
				OpenAPIDocs: openAPIDocs,
				Maintenance: maintenanceNotice(maint),
			},
		})
	}
}

func maintenanceNotice(svc *maintenance.Service) *MaintenanceNotice {
	if svc == nil {
		return nil
	}
	w := svc.Notice()
	if w == nil {
		return nil
	}
	return &MaintenanceNotice{Level: w.Level, Status: w.Status, Message: w.Message, StartsAt: w.StartsAt, EndsAt: w.EndsAt}
}

// buildDate returns the linked build date, or empty when none was linked in.
func buildDate() string {
	if config.HasBuildDate() {
		return config.BuildDate
	}
	return ""
}
