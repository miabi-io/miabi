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
	"net/http"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/controlmanager"
)

type userFinder interface {
	FindByID(id uint) (*models.User, error)
}

// AdminControlManagerHandler reports what the control manager found.
type AdminControlManagerHandler struct {
	svc   *controlmanager.Service
	users userFinder
}

func NewAdminControlManagerHandler(svc *controlmanager.Service, users userFinder) *AdminControlManagerHandler {
	return &AdminControlManagerHandler{svc: svc, users: users}
}

type RestoreFindingsRequest struct {
	Body struct {
		Keys []string `json:"keys" description:"Finding keys from the report; empty restores every confirmed finding with a recommended action"`
	} `json:"body"`
}

type RestoreFindingsResponse struct {
	Results []controlmanager.ManualResult `json:"results"`
}

func (h *AdminControlManagerHandler) Restore(c *okapi.Context, req *RestoreFindingsRequest) error {
	by := controlmanager.Actor{UserID: middlewares.UserID(c), Name: "a platform admin"}
	if u, err := h.users.FindByID(by.UserID); err == nil && u.Username != "" {
		by.Name = u.Username
	}
	res, err := h.svc.Restore(c.Request().Context(), req.Body.Keys, by)
	if errors.Is(err, controlmanager.ErrNoSweep) {
		return c.AbortWithError(http.StatusConflict, err)
	}
	if err != nil {
		return c.AbortInternalServerError("failed to restore workloads", err)
	}
	return ok(c, RestoreFindingsResponse{Results: res})
}

// A standby control plane never sweeps, so it reports no sweep.
func (h *AdminControlManagerHandler) Status(c *okapi.Context) error {
	return ok(c, h.svc.Status())
}
