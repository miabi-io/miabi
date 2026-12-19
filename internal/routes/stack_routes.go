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
	"github.com/miabi-io/miabi/internal/services/stack"
)

// Viewer reads; Developer creates, edits and assigns apps; Admin deletes.
func (r *Router) stackRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Stacks", Description: "Group applications into stacks."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/stacks"
	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.stack.List),
			Summary:     "List stacks",
			Request:     &handlers.ListStacksRequest{},
			Response:    &dto.Response[[]handlers.StackListItem]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.stack.Create),
			Summary:       "Create a stack",
			Request:       &handlers.CreateStackRequest{},
			Response:      &dto.Response[models.Stack]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:        http.MethodPost,
			Path:          base + "/import",
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.stack.Import),
			Summary:       "Import a stack from docker-compose",
			Request:       &handlers.ImportStackRequest{},
			Response:      &dto.Response[stack.ImportResult]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{stackID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.stack.Get,
			Summary:     "Get a stack with its apps",
			Response:    &dto.Response[models.Stack]{},
		},
		{
			Method:      http.MethodPatch,
			Path:        base + "/{stackID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.stack.Update),
			Summary:     "Update a stack",
			Request:     &handlers.UpdateStackRequest{},
			Response:    &dto.Response[models.Stack]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{stackID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     okapi.H(r.h.stack.Delete),
			Summary:     "Delete a stack (detaches its apps)",
			Request:     &handlers.StackDeleteRequest{},
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{stackID}/apps/{appID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.stack.AddApp,
			Summary:     "Add an application to a stack",
			Response:    &dto.Response[models.Stack]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{stackID}/apps/{appID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.stack.RemoveApp,
			Summary:     "Remove an application from a stack",
			Response:    &dto.Response[models.Stack]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{stackID}/start",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.stack.Start,
			Summary:     "Start all applications in a stack",
			Response:    &dto.Response[[]stack.AppActionResult]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{stackID}/stop",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.stack.Stop,
			Summary:     "Stop all applications in a stack",
			Response:    &dto.Response[[]stack.AppActionResult]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{stackID}/restart",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.stack.Restart),
			Summary:     "Restart all applications in a stack",
			Request:     &handlers.StackRestartRequest{},
			Response:    &dto.Response[[]stack.AppActionResult]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{stackID}/deploy",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.stack.DeployAll,
			Summary:     "Deploy all applications in a stack",
			Response:    &dto.Response[[]stack.DeployResult]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{stackID}/deploy-outdated",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.stack.DeployOutdated,
			Summary:     "Deploy only the stack's applications that need a redeploy",
			Response:    &dto.Response[[]stack.DeployResult]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{stackID}/events",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.stack.Events,
			Summary:     "List a stack's combined activity feed",
			Response:    &dto.Response[[]models.AppEvent]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{stackID}/env",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.stack.ListEnvVars,
			Summary:     "List a stack's shared env vars",
			Response:    &dto.Response[[]models.StackEnvVar]{},
		},
		{
			Method:      http.MethodPut,
			Path:        base + "/{stackID}/env",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.stack.SetEnvVar),
			Summary:     "Set a shared env var",
			Request:     &handlers.SetStackEnvVarRequest{},
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{stackID}/env/import",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.stack.ImportEnvVars),
			Summary:     "Bulk-import shared env vars from .env",
			Request:     &handlers.ImportEnvVarsRequest{},
			Response:    &dto.Response[handlers.StackImportEnvVarsResponse]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{stackID}/env/{key}/reveal",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.stack.RevealEnvVar,
			Summary:     "Reveal a shared env var's value (admin)",
			Response:    &dto.Response[handlers.RevealedEnvVar]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{stackID}/env/{key}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.stack.DeleteEnvVar,
			Summary:     "Delete a shared env var",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}
