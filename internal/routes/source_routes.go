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

func (r *Router) registryRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Registries", Description: "Container registry credentials for pulling private images."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/registries"

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.registry.List,
			Summary:     "List registries",
			Response:    &dto.Response[[]models.Registry]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.registry.Create),
			Summary:       "Add a registry credential",
			Request:       &handlers.CreateRegistryRequest{},
			Response:      &dto.Response[models.Registry]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{registryID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.registry.Get,
			Summary:     "Get a registry",
			Response:    &dto.Response[models.Registry]{},
		},
		{
			Method:      http.MethodPatch,
			Path:        base + "/{registryID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.registry.Update),
			Summary:     "Update a registry credential",
			Request:     &handlers.UpdateRegistryRequest{},
			Response:    &dto.Response[models.Registry]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{registryID}/test",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.registry.Test,
			Summary:     "Test registry authentication",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{registryID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.registry.Delete,
			Summary:     "Delete a registry credential",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}

func (r *Router) gitRepositoryRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Git Repositories", Description: "Git credentials for cloning private repositories."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/git-repositories"

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.gitRepo.List,
			Summary:     "List git repositories",
			Response:    &dto.Response[[]models.GitRepository]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.gitRepo.Create),
			Summary:       "Add a git repository credential",
			Request:       &handlers.CreateGitRepoRequest{},
			Response:      &dto.Response[models.GitRepository]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{gitRepoID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.gitRepo.Get,
			Summary:     "Get a git repository",
			Response:    &dto.Response[models.GitRepository]{},
		},
		{
			Method:      http.MethodPatch,
			Path:        base + "/{gitRepoID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.gitRepo.Update),
			Summary:     "Update a git repository credential",
			Request:     &handlers.UpdateGitRepoRequest{},
			Response:    &dto.Response[models.GitRepository]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{gitRepoID}/test",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.gitRepo.Test,
			Summary:     "Test git connection",
			Response:    &dto.Response[models.GitRepository]{},
			Options: []okapi.RouteOption{
				okapi.DocResponseDescription(200, "The repository with its recorded test outcome; {message} if it could not be reloaded"),
			},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{gitRepoID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.gitRepo.Delete,
			Summary:     "Delete a git repository credential",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			// Asked before an app exists to hang the question off.
			Method:      http.MethodPost,
			Path:        "/{workspace}/git/inspect",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.gitInspect.Inspect),
			Summary:     "Inspect a repository for a Dockerfile and pipeline-as-code",
			Request:     &handlers.InspectGitRequest{},
			Response:    &dto.Response[handlers.InspectGitResponse]{},
		},
	}
}
