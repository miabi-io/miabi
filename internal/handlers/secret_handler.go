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
	"github.com/miabi-io/miabi/internal/listsort"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/secret"
)

// Values are write-only, returned only via the admin-only, audited reveal endpoint.
type SecretHandler struct {
	svc   *secret.Service
	audit *audit.Logger
}

func NewSecretHandler(svc *secret.Service, auditLog *audit.Logger) *SecretHandler {
	return &SecretHandler{svc: svc, audit: auditLog}
}

type CreateSecretRequest struct {
	Body CreateSecretRequestBody `json:"body"`
}

type CreateSecretRequestBody struct {
	Name        string `json:"name" required:"true"`
	Value       string `json:"value" required:"true"`
	Description string `json:"description"`
}

type UpdateSecretRequest struct {
	Body UpdateSecretRequestBody `json:"body"`
}

type UpdateSecretRequestBody struct {
	// Blank keeps the stored value; a new value rotates the secret.
	Value       string `json:"value"`
	Description string `json:"description"`
}

type SecretListRequest struct {
	Search  string `query:"search" description:"Case-insensitive substring match on name or description"`
	Managed string `query:"managed" description:"true for platform-managed secrets only, false for user secrets only; absent or any other value means no filter"`
	Page    int    `query:"page" default:"0" description:"Zero-based page index"`
	Size    int    `query:"size" default:"20" description:"Page size; values outside 1-100 fall back to 20"`
	Sort    string `query:"sort" enum:"name,-name,created_at,-created_at,updated_at,-updated_at" description:"Order by this field, - prefixed for descending; absent keeps name order"`
}

func (h *SecretHandler) List(c *okapi.Context, req *SecretListRequest) error {
	page, size, offset := normalizePageParams(req.Page, req.Size)
	field, desc, err := listsort.Check(req.Sort, secretSortColumns)
	if err != nil {
		return c.AbortBadRequest(err.Error())
	}
	secrets, total, err := h.svc.ListPaged(middlewares.WorkspaceID(c), req.Search, managedFilter(req.Managed), field, desc, size, offset)
	if err != nil {
		return c.AbortInternalServerError("failed to list secrets", err)
	}
	return paginated(c, secrets, total, page, size)
}

func (h *SecretHandler) Create(c *okapi.Context, req *CreateSecretRequest) error {
	wsID := middlewares.WorkspaceID(c)
	actor := middlewares.UserID(c)
	sec, err := h.svc.Create(wsID, req.Body.Name, req.Body.Value, req.Body.Description, &actor)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "secret.create", sec.ID)
	return created(c, sec)
}

func (h *SecretHandler) Update(c *okapi.Context, req *UpdateSecretRequest) error {
	wsID := middlewares.WorkspaceID(c)
	actor := middlewares.UserID(c)
	sec, err := h.svc.Update(wsID, h.id(c), req.Body.Value, req.Body.Description, &actor)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "secret.update", sec.ID)
	return ok(c, sec)
}

type SecretRevealResponse struct {
	Value string `json:"value"`
}

// Reveal returns a secret's decrypted value (admin only, audited).
func (h *SecretHandler) Reveal(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	val, err := h.svc.Reveal(wsID, h.id(c))
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "secret.reveal", h.id(c))
	return ok(c, SecretRevealResponse{Value: val})
}

type SecretUsageApp struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

// Usage lists the apps that reference a secret.
func (h *SecretHandler) Usage(c *okapi.Context) error {
	apps, err := h.svc.Usage(middlewares.WorkspaceID(c), h.id(c))
	if err != nil {
		return h.mapErr(c, err)
	}
	out := make([]SecretUsageApp, 0, len(apps))
	for i := range apps {
		out = append(out, SecretUsageApp{ID: apps[i].ID, Name: apps[i].Name})
	}
	return ok(c, out)
}

func (h *SecretHandler) Delete(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	if err := h.svc.Delete(wsID, h.id(c)); err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "secret.delete", h.id(c))
	return message(c, "secret deleted")
}

func (h *SecretHandler) id(c *okapi.Context) uint {
	id, _ := resolveID(c.Param("secretID"), h.svc.IDByUID)
	return id
}

func (h *SecretHandler) mapErr(c *okapi.Context, err error) error {
	switch {
	case errors.Is(err, secret.ErrNotFound):
		return c.AbortNotFound("secret not found")
	case errors.Is(err, secret.ErrNameTaken):
		return c.AbortWithError(409, err)
	case errors.Is(err, secret.ErrInvalidName):
		return c.AbortBadRequest("invalid secret name (use letters, digits, _ or -)")
	case errors.Is(err, secret.ErrNoValue):
		return c.AbortBadRequest("a value is required")
	case errors.Is(err, secret.ErrInUse):
		return c.AbortWithError(409, err)
	case errors.Is(err, secret.ErrManaged):
		return c.AbortWithError(409, err)
	default:
		return c.AbortInternalServerError("secret operation failed", err)
	}
}

func (h *SecretHandler) record(c *okapi.Context, wsID uint, action string, id uint) {
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{ActorID: &actor, WorkspaceID: &wsID, Action: action, TargetType: "secret", TargetID: strconv.Itoa(int(id)), IP: c.RealIP()})
}
