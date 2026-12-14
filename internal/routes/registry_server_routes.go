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
	"github.com/miabi-io/miabi/internal/services/registryserver"
)

func (r *Router) registryServerRoutes() []okapi.RouteDefinition {
	admin := r.v1.Group("/admin").WithTagInfo(okapi.GroupTag{Name: "Admin", Description: "Platform administration."})
	ws := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Workspaces", Description: "Workspaces."})
	adminMw := []okapi.Middleware{r.authenticate, r.systemAdmin}
	scoped := []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(models.WorkspaceRoleViewer)}

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        "/registry/settings",
			Group:       admin,
			Middlewares: adminMw,
			Handler:     r.h.adminRegistry.GetSettings,
			Summary:     "Get internal registry settings",
			Response:    &dto.Response[handlers.RegistrySettingsView]{},
		},
		{
			Method:      http.MethodPut,
			Path:        "/registry/settings",
			Group:       admin,
			Middlewares: adminMw,
			Handler:     okapi.H(r.h.adminRegistry.UpdateSettings),
			Summary:     "Update internal registry settings",
			Request:     &handlers.UpdateRegistrySettingsRequest{},
			Response:    &dto.Response[handlers.RegistrySettingsView]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/registry/runtime",
			Group:       admin,
			Middlewares: adminMw,
			Handler:     r.h.adminRegistry.Runtime,
			Summary:     "Get the registry container's live state and resource usage",
			Response:    &dto.Response[registryserver.Runtime]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/registry/usage",
			Group:       admin,
			Middlewares: adminMw,
			Handler:     r.h.adminRegistry.Usage,
			Summary:     "Registry storage used by each workspace",
			Response:    &dto.Response[handlers.AdminRegistryUsage]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/registry/retention",
			Group:       admin,
			Middlewares: adminMw,
			Handler:     r.h.registryRetention.GetPolicy,
			Summary:     "Get the registry retention policy",
			Response:    &dto.Response[models.RegistryRetention]{},
		},
		{
			Method:      http.MethodPut,
			Path:        "/registry/retention",
			Group:       admin,
			Middlewares: adminMw,
			Handler:     okapi.H(r.h.registryRetention.UpdatePolicy),
			Summary:     "Update the registry retention policy",
			Request:     &handlers.UpdateRetentionPolicyRequest{},
			Response:    &dto.Response[models.RegistryRetention]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/registry/retention/runs",
			Group:       admin,
			Middlewares: adminMw,
			Handler:     okapi.H(r.h.registryRetention.StartRun),
			Summary:     "Run the retention policy now, or preview it with dry_run",
			Request:     &handlers.StartRetentionRequest{},
			Response:    &dto.Response[models.RegistryRetentionRun]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/registry/retention/runs",
			Group:       admin,
			Middlewares: adminMw,
			Handler:     r.h.registryRetention.Runs,
			Summary:     "Recent retention runs and previews",
			Response:    &dto.Response[[]models.RegistryRetentionRun]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/registry/retention/runs/{id}",
			Group:       admin,
			Middlewares: adminMw,
			Handler:     r.h.registryRetention.Run,
			Summary:     "One retention run with its per-workspace report",
			Response:    &dto.Response[handlers.RetentionRunDetail]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/registry/gc",
			Group:       admin,
			Middlewares: adminMw,
			Handler:     r.h.adminRegistry.RunGC,
			Summary:     "Run registry garbage collection",
			Response:    &dto.Response[dto.MessageData]{},
		},

		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/registry",
			Group:       ws,
			Middlewares: scoped,
			Handler:     r.h.registryServer.Info,
			Summary:     "Workspace registry connection info",
			Response:    &dto.Response[handlers.RegistryInfo]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/registry/repositories",
			Group:       ws,
			Middlewares: scoped,
			Handler:     okapi.H(r.h.registryServer.Repositories),
			Summary:     "List workspace registry repositories (paged)",
			Request:     &handlers.RegistryRepositoriesRequest{},
			Response:    &dto.PageableResponse[registryserver.RepositorySummary]{},
		},
		{
			// ?name= rather than a path segment: an image name may contain slashes.
			Method:      http.MethodGet,
			Path:        "/{workspace}/registry/repository",
			Group:       ws,
			Middlewares: scoped,
			Handler:     okapi.H(r.h.registryServer.RepositoryOverview),
			Summary:     "Get a registry repository's overview",
			Request:     &handlers.RegistryRepositoryRequest{},
			Response:    &dto.Response[registryserver.RepositoryOverview]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/registry/repository/tags",
			Group:       ws,
			Middlewares: scoped,
			Handler:     okapi.H(r.h.registryServer.RepositoryTags),
			Summary:     "List a registry repository's tags (paged)",
			Request:     &handlers.RegistryRepositoryTagsRequest{},
			Response:    &dto.PageableResponse[registryserver.TagInfo]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        "/{workspace}/registry/repositories/{repo}/tags/{tag}",
			Group:       ws,
			Middlewares: []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(models.WorkspaceRoleDeveloper)},
			Handler:     r.h.registryServer.DeleteTag,
			Summary:     "Delete a registry tag, and every tag on the same image",
			Response:    &dto.Response[handlers.DeleteTagResponse]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/{workspace}/registry/repository/tags/select",
			Group:       ws,
			Middlewares: []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(models.WorkspaceRoleDeveloper)},
			Handler:     okapi.H(r.h.registryServer.SelectTags),
			Summary:     "Pick tags by rule (keep newest N, older than N days); deletes nothing",
			Request:     &handlers.SelectTagsRequest{},
			Response:    &dto.Response[registryserver.Selection]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        "/{workspace}/registry/repository",
			Group:       ws,
			Middlewares: []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(models.WorkspaceRoleAdmin)},
			Handler:     okapi.H(r.h.registryServer.DeleteRepository),
			Request:     &handlers.RegistryRepositoryRequest{},
			Summary:     "Delete every image in a repository; refused if any is in use",
			Response:    &dto.Response[registryserver.DeleteResult]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/registry/retention",
			Group:       ws,
			Middlewares: scoped,
			Handler:     r.h.registryRetention.GetWorkspace,
			Summary:     "The platform's registry retention policy and this workspace's choice",
			Response:    &dto.Response[handlers.WorkspaceRetention]{},
		},
		{
			Method:      http.MethodPut,
			Path:        "/{workspace}/registry/retention",
			Group:       ws,
			Middlewares: []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(models.WorkspaceRoleAdmin)},
			Handler:     okapi.H(r.h.registryRetention.UpdateWorkspace),
			Summary:     "Opt this workspace out of registry retention, or keep more images",
			Request:     &handlers.UpdateWorkspaceRetentionRequest{},
			Response:    &dto.Response[models.RegistryRetentionOverride]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/{workspace}/registry/retention/run",
			Group:       ws,
			Middlewares: []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(models.WorkspaceRoleAdmin)},
			Handler:     okapi.H(r.h.registryRetention.RunWorkspace),
			Summary:     "Apply the platform retention rule to this workspace now, or preview it with dry_run",
			Request:     &handlers.WorkspaceRetentionRunRequest{},
			Response:    &dto.Response[registryserver.RetentionWorkspaceReport]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/registry/usage",
			Group:       ws,
			Middlewares: scoped,
			Handler:     r.h.registryServer.Usage,
			Summary:     "Registry storage used by the workspace, per repository",
			Response:    &dto.Response[registryserver.Usage]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/{workspace}/registry/repository/tags/delete",
			Group:       ws,
			Middlewares: []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(models.WorkspaceRoleDeveloper)},
			Handler:     okapi.H(r.h.registryServer.DeleteTags),
			Summary:     "Delete several registry tags, or preview it with dry_run",
			Request:     &handlers.DeleteTagsRequest{},
			Response:    &dto.Response[registryserver.DeleteResult]{},
		},

		// Unauthenticated, gateway-only; hit on every /v2/* request to allow/deny by docker Basic credentials.
		{
			Method:  http.MethodPost,
			Path:    "/internal/registry/auth",
			Handler: r.h.registryServer.Authenticate,
			Tags:    []string{"Internal"},
			Summary: "Registry forwardAuth (gateway-only)",
			Options: []okapi.RouteOption{
				okapi.DocResponseDescription(200, "Plain-text \"ok\": access allowed; X-Miabi-Registry-Namespace, X-Miabi-Workspace, X-Miabi-Workspace-Id and X-Miabi-User-Id headers carry the identity"),
				okapi.DocResponseDescription(401, "Credentials missing or rejected; WWW-Authenticate carries the registry Basic challenge"),
				okapi.DocResponseDescription(403, "Authenticated but not allowed to access this repository or action"),
			},
		},
		{
			// docker login's /v2/ probe is a GET and some forwardAuth setups replay the original method.
			Method:  http.MethodGet,
			Path:    "/internal/registry/auth",
			Handler: r.h.registryServer.Authenticate,
			Tags:    []string{"Internal"},
			Summary: "Registry forwardAuth (gateway-only)",
			Options: []okapi.RouteOption{
				okapi.DocResponseDescription(200, "Plain-text \"ok\": access allowed; X-Miabi-Registry-Namespace, X-Miabi-Workspace, X-Miabi-Workspace-Id and X-Miabi-User-Id headers carry the identity"),
				okapi.DocResponseDescription(401, "Credentials missing or rejected; WWW-Authenticate carries the registry Basic challenge"),
				okapi.DocResponseDescription(403, "Authenticated but not allowed to access this repository or action"),
			},
		},
	}
}
