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
	"strconv"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/registry"
)

type RegistryHandler struct {
	svc   *registry.Service
	audit *audit.Logger
}

func NewRegistryHandler(svc *registry.Service, auditLog *audit.Logger) *RegistryHandler {
	return &RegistryHandler{svc: svc, audit: auditLog}
}

type CreateRegistryRequest struct {
	Body CreateRegistryRequestBody `json:"body"`
}

type CreateRegistryRequestBody struct {
	Name     string `json:"name" required:"true"`
	Server   string `json:"server"`
	Username string `json:"username"`
	Secret   string `json:"secret" required:"true"`
}

type UpdateRegistryRequest struct {
	Body UpdateRegistryRequestBody `json:"body"`
}

type UpdateRegistryRequestBody struct {
	Name     string `json:"name"`
	Server   string `json:"server"`
	Username string `json:"username"`
	Secret   string `json:"secret"`
}

func (h *RegistryHandler) Create(c *okapi.Context, req *CreateRegistryRequest) error {
	wsID := middlewares.WorkspaceID(c)
	reg, err := h.svc.Create(wsID, registry.Input{
		Name: req.Body.Name, Server: req.Body.Server, Username: req.Body.Username, Secret: req.Body.Secret,
	})
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "registry.create", reg.ID)
	return created(c, reg)
}

func (h *RegistryHandler) List(c *okapi.Context) error {
	regs, err := h.svc.List(middlewares.WorkspaceID(c))
	if err != nil {
		return c.AbortInternalServerError("failed to list registries", err)
	}
	return ok(c, regs)
}

func (h *RegistryHandler) Get(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid registry id")
	}
	reg, err := h.svc.Get(middlewares.WorkspaceID(c), id)
	if err != nil {
		return c.AbortNotFound("registry not found")
	}
	return ok(c, reg)
}

func (h *RegistryHandler) Update(c *okapi.Context, req *UpdateRegistryRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid registry id")
	}
	wsID := middlewares.WorkspaceID(c)
	reg, err := h.svc.Update(wsID, id, registry.Input{
		Name: req.Body.Name, Server: req.Body.Server, Username: req.Body.Username, Secret: req.Body.Secret,
	})
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "registry.update", reg.ID)
	return ok(c, reg)
}

func (h *RegistryHandler) Delete(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid registry id")
	}
	wsID := middlewares.WorkspaceID(c)
	if err := h.svc.Delete(wsID, id); err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "registry.delete", id)
	return message(c, "registry deleted")
}

func (h *RegistryHandler) Test(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid registry id")
	}
	if err := h.svc.TestConnection(c.Request().Context(), middlewares.WorkspaceID(c), id); err != nil {
		if errors.Is(err, registry.ErrNotFound) {
			return c.AbortNotFound("registry not found")
		}
		return c.AbortWithError(400, err)
	}
	return message(c, "authentication succeeded")
}

func (h *RegistryHandler) id(c *okapi.Context) (uint, error) {
	id, err := strconv.Atoi(c.Param("registryID"))
	if err != nil || id <= 0 {
		return 0, errors.New("invalid registry id")
	}
	return uint(id), nil
}

func (h *RegistryHandler) record(c *okapi.Context, wsID uint, action string, id uint) {
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{ActorID: &actor, WorkspaceID: &wsID, Action: action, TargetType: "registry", TargetID: strconv.Itoa(int(id)), IP: c.RealIP()})
}

func (h *RegistryHandler) mapErr(c *okapi.Context, err error) error {
	switch {
	case errors.Is(err, registry.ErrNameTaken):
		return c.AbortWithError(409, err)
	case errors.Is(err, registry.ErrNameRequired), errors.Is(err, registry.ErrSecretRequired),
		errors.Is(err, registry.ErrUnknownSecret), errors.Is(err, registry.ErrServerChangeNeedsSecret):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, registry.ErrNotFound):
		return c.AbortNotFound("registry not found")
	default:
		return c.AbortInternalServerError("registry operation failed", err)
	}
}
