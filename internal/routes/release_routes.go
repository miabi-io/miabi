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
	"github.com/miabi-io/miabi/internal/services/release"
)

func (r *Router) environmentRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Environments", Description: "Promotion stages (dev → staging → prod) with approval policy."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/environments"

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.environment.List,
			Summary:     "List environments",
			Response:    &dto.Response[[]models.Environment]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.environment.Create),
			Summary:       "Create an environment",
			Request:       &handlers.EnvironmentRequest{},
			Response:      &dto.Response[models.Environment]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{environmentID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.environment.Get,
			Summary:     "Get an environment",
			Response:    &dto.Response[models.Environment]{},
		},
		{
			Method:      http.MethodPatch,
			Path:        base + "/{environmentID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.environment.Update),
			Summary:     "Update an environment",
			Request:     &handlers.EnvironmentRequest{},
			Response:    &dto.Response[models.Environment]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{environmentID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.environment.Delete,
			Summary:     "Delete an environment",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}

func (r *Router) releaseRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Releases", Description: "Promotable release artifacts with approval gates."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/releases"

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.release.List),
			Request:     &handlers.ReleaseListRequest{},
			Response:    &dto.PageableResponse[release.View]{},
			Summary:     "List releases",
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{releaseID}/approvals",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.release.Approvals,
			Summary:     "Release approval status",
			Response:    &dto.Response[release.ApprovalStatus]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{releaseID}/approve",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.release.Approve),
			Summary:     "Approve a release for an environment",
			Request:     &handlers.ApproveReleaseRequest{},
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base + "/{releaseID}/promote",
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.release.Promote),
			Summary:       "Promote a release into an environment",
			Request:       &handlers.PromoteReleaseRequest{},
			Response:      &dto.Response[models.Deployment]{},
			DefaultStatus: http.StatusCreated,
		},
	}
}
