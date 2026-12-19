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

package routes

import (
	"net/http"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/dto"
	"github.com/miabi-io/miabi/internal/handlers"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/maintenance"
)

func (r *Router) maintenanceRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/admin/maintenance").WithTagInfo(okapi.GroupTag{Name: "Maintenance", Description: "Platform maintenance windows."})
	admin := []okapi.Middleware{r.authenticate, r.systemAdmin}
	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        "",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.adminMaintenance.State,
			Summary:     "Get the active and upcoming maintenance windows",
			Response:    &dto.Response[maintenance.State]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/history",
			Group:       g,
			Middlewares: admin,
			Handler:     okapi.H(r.h.adminMaintenance.History),
			Summary:     "List ended maintenance windows",
			Request:     &handlers.MaintenanceHistoryRequest{},
			Response:    &dto.PageableResponse[models.MaintenanceWindow]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/preflight",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.adminMaintenance.Preflight,
			Summary:     "Check in-flight work, backups and connected nodes before maintenance",
			Response:    &dto.Response[maintenance.Preflight]{},
		},
		{
			Method:        http.MethodPost,
			Path:          "",
			Group:         g,
			Middlewares:   admin,
			Handler:       okapi.H(r.h.adminMaintenance.Start),
			Summary:       "Start or schedule a maintenance window",
			Request:       &handlers.StartMaintenanceRequest{},
			Response:      &dto.Response[models.MaintenanceWindow]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodPatch,
			Path:        "/{id}",
			Group:       g,
			Middlewares: admin,
			Handler:     okapi.H(r.h.adminMaintenance.Update),
			Summary:     "Edit an active or scheduled maintenance window",
			Request:     &handlers.UpdateMaintenanceRequest{},
			Response:    &dto.Response[models.MaintenanceWindow]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/{id}/end",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.adminMaintenance.End,
			Summary:     "End an active maintenance window or cancel a scheduled one",
			Response:    &dto.Response[models.MaintenanceWindow]{},
		},
	}
}
