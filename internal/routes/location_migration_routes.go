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
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
)

// Admins only, reads included: a migration deletes data and its plan lists every volume and database.
func (r *Router) locationMigrationRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{
		Name:        "Location Migration",
		Description: "Move an application, its volumes and its databases to another location while it keeps serving (Enterprise).",
	})
	admin := []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(models.WorkspaceRoleAdmin)}
	const app = "/{workspace}/apps/{appID}/migrations"
	const one = "/{workspace}/migrations/{migrationID}"
	platform := r.v1.Group("/admin").WithTagInfo(okapi.GroupTag{Name: "Admin"})

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodPost,
			Path:        app + "/plan",
			Group:       g,
			Middlewares: admin,
			Handler:     okapi.H(r.h.migration.Plan),
			Summary:     "Plan moving an application to another location (dry run)",
			Request:     &handlers.MigrationPlanRequest{},
			Response:    &dto.Response[models.MigrationPlan]{},
		},
		{
			Method:      http.MethodPost,
			Path:        app,
			Group:       g,
			Middlewares: admin,
			Handler:     okapi.H(r.h.migration.Start),
			Summary:     "Start moving an application to another location",
			Request:     &handlers.StartMigrationRequest{},
			Response:    &dto.Response[models.LocationMigration]{},
		},
		{
			Method:      http.MethodGet,
			Path:        app,
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.migration.ListForApp,
			Summary:     "List an application's migrations",
			Response:    &dto.Response[[]models.LocationMigration]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/migrations",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.migration.List,
			Summary:     "List the workspace's migrations",
			Response:    &dto.Response[[]models.LocationMigration]{},
		},
		{
			Method:      http.MethodGet,
			Path:        one,
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.migration.Get,
			Summary:     "Get a migration with its progress and report",
			Response:    &dto.Response[models.LocationMigration]{},
		},
		{
			Method:      http.MethodGet,
			Path:        one + "/events",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.migration.Events,
			Summary:     "Stream a migration's progress (SSE)",
			Options: []okapi.RouteOption{
				okapi.DocResponseDescription(200, "Server-sent events stream: migration progress events"),
			},
		},
		{
			Method:      http.MethodPost,
			Path:        one + "/cutover",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.migration.Cutover,
			Summary:     "Cut over a migration waiting for it",
			Response:    &dto.Response[models.LocationMigration]{},
		},
		{
			Method:      http.MethodPost,
			Path:        one + "/cancel",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.migration.Cancel,
			Summary:     "Cancel a migration before the application goes down",
			Response:    &dto.Response[models.LocationMigration]{},
		},
		{
			Method:      http.MethodPost,
			Path:        one + "/rollback",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.migration.Rollback,
			Summary:     "Roll a migration back to the source location",
			Response:    &dto.Response[models.LocationMigration]{},
		},
		{
			Method:      http.MethodPost,
			Path:        one + "/finalize",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.migration.Finalize,
			Summary:     "Delete the source copy now, ending the rollback window",
			Response:    &dto.Response[models.LocationMigration]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/migrations",
			Group:       platform,
			Middlewares: []okapi.Middleware{r.authenticate, r.systemAdmin},
			Handler:     r.h.migration.AdminList,
			Summary:     "List every location migration on the platform",
			Response:    &dto.Response[[]models.LocationMigration]{},
		},
	}
}
