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

// Viewer lists keys and digests; Developer mutates; Admin reveals content, mirroring the Vault.
func (r *Router) configRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Configs", Description: "Workspace configuration files, mounted into applications as read-only files."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/configs"

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.config.List),
			Request:     &handlers.ConfigListRequest{},
			Response:    &dto.PageableResponse[handlers.ConfigView]{},
			Summary:     "List configs (keys and digests, no content)",
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.config.Create),
			Summary:       "Create a config",
			Request:       &handlers.CreateConfigRequest{},
			Response:      &dto.Response[handlers.ConfigView]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{configID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.config.Get,
			Summary:     "Get a config (keys and digests, no content)",
			Response:    &dto.Response[handlers.ConfigView]{},
		},
		{
			Method:      http.MethodPut,
			Path:        base + "/{configID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.config.Update),
			Summary:     "Update a config's files",
			Request:     &handlers.UpdateConfigRequest{},
			Response:    &dto.Response[handlers.ConfigView]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{configID}/reveal",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.config.Reveal,
			Summary:     "Reveal a config's file content (admin)",
			Response:    &dto.Response[handlers.ConfigRevealResponse]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{configID}/usage",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.config.Usage,
			Summary:     "List apps mounting a config",
			Response:    &dto.Response[[]handlers.ConfigUsageApp]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{configID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.config.Delete,
			Summary:     "Delete a config",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}
