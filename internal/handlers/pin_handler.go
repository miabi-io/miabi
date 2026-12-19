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
	"errors"
	"fmt"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

type PinHandler struct {
	pins *repositories.UserPinRepository
}

func NewPinHandler(pins *repositories.UserPinRepository) *PinHandler { return &PinHandler{pins: pins} }

type PinRequest struct {
	Kind       string `path:"kind" enum:"application,database,volume,stack" description:"Kind of resource to pin"`
	ResourceID uint   `path:"resourceId" description:"ID of the resource in this workspace"`
}

func (h *PinHandler) List(c *okapi.Context) error {
	pins, err := h.pins.List(middlewares.UserID(c), middlewares.WorkspaceID(c))
	if err != nil {
		return c.AbortInternalServerError("failed to list pins", err)
	}
	return ok(c, pins)
}

func (h *PinHandler) Pin(c *okapi.Context, req *PinRequest) error {
	wsID := middlewares.WorkspaceID(c)
	exists, err := h.pins.ResourceExists(wsID, req.Kind, req.ResourceID)
	if err != nil {
		return c.AbortInternalServerError("failed to pin", err)
	}
	if !exists {
		return c.AbortNotFound(req.Kind + " not found")
	}
	pin := models.UserPin{UserID: middlewares.UserID(c), WorkspaceID: wsID, Kind: req.Kind, ResourceID: req.ResourceID}
	if err := h.pins.Pin(&pin); err != nil {
		if errors.Is(err, repositories.ErrPinLimit) {
			return c.AbortConflict(fmt.Sprintf("You can pin up to %d resources in a workspace; unpin one first.", repositories.MaxPinsPerWorkspace))
		}
		return c.AbortInternalServerError("failed to pin", err)
	}
	return message(c, "pinned")
}

func (h *PinHandler) Unpin(c *okapi.Context, req *PinRequest) error {
	if err := h.pins.Unpin(middlewares.UserID(c), middlewares.WorkspaceID(c), req.Kind, req.ResourceID); err != nil {
		return c.AbortInternalServerError("failed to unpin", err)
	}
	return message(c, "unpinned")
}
