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

// Pins are a personal view, so a viewer may keep their own; they never change what others see.
func (r *Router) pinRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Pins", Description: "Keep resources at the top of your own lists."})
	mw := []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(models.WorkspaceRoleViewer)}
	const base = "/{workspace}/pins"
	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: mw,
			Handler:     r.h.pin.List,
			Summary:     "List your pinned resources",
			Response:    &dto.Response[[]models.UserPin]{},
		},
		{
			Method:      http.MethodPut,
			Path:        base + "/{kind}/{resourceId}",
			Group:       g,
			Middlewares: mw,
			Handler:     okapi.H(r.h.pin.Pin),
			Summary:     "Pin a resource to the top of your lists",
			Request:     &handlers.PinRequest{},
			Response:    &dto.Response[any]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{kind}/{resourceId}",
			Group:       g,
			Middlewares: mw,
			Handler:     okapi.H(r.h.pin.Unpin),
			Summary:     "Unpin a resource",
			Request:     &handlers.PinRequest{},
			Response:    &dto.Response[any]{},
		},
	}
}
