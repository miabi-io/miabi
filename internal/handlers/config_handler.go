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
	"sort"
	"strconv"
	"strings"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/config"
)

// Sensitive content is returned only through the admin-only, audited reveal endpoint.
type ConfigHandler struct {
	svc   *config.Service
	audit *audit.Logger
}

func NewConfigHandler(svc *config.Service, auditLog *audit.Logger) *ConfigHandler {
	return &ConfigHandler{svc: svc, audit: auditLog}
}

type CreateConfigRequest struct {
	Body CreateConfigRequestBody `json:"body"`
}

type CreateConfigRequestBody struct {
	Name        string            `json:"name" required:"true"`
	DisplayName string            `json:"display_name"`
	Description string            `json:"description"`
	Data        map[string]string `json:"data" required:"true"`
	Mode        string            `json:"mode"`
	Sensitive   bool              `json:"sensitive"`
	Delimiters  []string          `json:"delimiters"`
}

type UpdateConfigRequest struct {
	Body UpdateConfigRequestBody `json:"body"`
}

type UpdateConfigRequestBody struct {
	// Omitting Data keeps the stored files; sending it replaces them wholesale.
	Data        map[string]string `json:"data"`
	DisplayName string            `json:"display_name"`
	Description string            `json:"description"`
	Mode        string            `json:"mode"`
	Delimiters  []string          `json:"delimiters"`
}

// Never content, always file keys and sizes so the UI can render without a reveal.
type ConfigView struct {
	*models.Config
	Keys  []string       `json:"keys"`
	Sizes map[string]int `json:"sizes"`
}

func (h *ConfigHandler) view(cfg *models.Config) (*ConfigView, error) {
	data, err := h.svc.Data(cfg)
	if err != nil {
		return nil, err
	}
	v := &ConfigView{Config: cfg, Keys: make([]string, 0, len(data)), Sizes: map[string]int{}}
	for k, content := range data {
		v.Keys = append(v.Keys, k)
		v.Sizes[k] = len(content)
	}
	sort.Strings(v.Keys)
	return v, nil
}

type ConfigListRequest struct {
	Search  string `query:"search" description:"Case-insensitive substring match on name or description"`
	Managed string `query:"managed" description:"true for platform-managed configs only, false for user configs only; absent or any other value means no filter"`
	Page    int    `query:"page" default:"0" description:"Zero-based page index"`
	Size    int    `query:"size" default:"20" description:"Page size; values outside 1-100 fall back to 20"`
}

// Unknown values mean no filter, so a typo cannot silently narrow the list.
func managedFilter(v string) *bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true":
		b := true
		return &b
	case "false":
		b := false
		return &b
	}
	return nil
}

func (h *ConfigHandler) List(c *okapi.Context, req *ConfigListRequest) error {
	page, size, offset := normalizePageParams(req.Page, req.Size)
	configs, total, err := h.svc.ListPaged(middlewares.WorkspaceID(c), req.Search, managedFilter(req.Managed), size, offset)
	if err != nil {
		return c.AbortInternalServerError("failed to list configs", err)
	}
	views := make([]*ConfigView, 0, len(configs))
	for i := range configs {
		v, verr := h.view(&configs[i])
		if verr != nil {
			return c.AbortInternalServerError("failed to read config", verr)
		}
		views = append(views, v)
	}
	return paginated(c, views, total, page, size)
}

func (h *ConfigHandler) Get(c *okapi.Context) error {
	cfg, err := h.svc.Get(middlewares.WorkspaceID(c), h.id(c))
	if err != nil {
		return h.mapErr(c, err)
	}
	v, err := h.view(cfg)
	if err != nil {
		return c.AbortInternalServerError("failed to read config", err)
	}
	return ok(c, v)
}

func (h *ConfigHandler) Create(c *okapi.Context, req *CreateConfigRequest) error {
	wsID := middlewares.WorkspaceID(c)
	actor := middlewares.UserID(c)
	cfg, err := h.svc.Create(wsID, config.Input{
		Name: req.Body.Name, DisplayName: req.Body.DisplayName, Description: req.Body.Description,
		Data: req.Body.Data, Mode: req.Body.Mode, Sensitive: req.Body.Sensitive, Delimiters: req.Body.Delimiters,
	}, &actor)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "config.create", cfg.ID)
	v, err := h.view(cfg)
	if err != nil {
		return c.AbortInternalServerError("failed to read config", err)
	}
	return created(c, v)
}

func (h *ConfigHandler) Update(c *okapi.Context, req *UpdateConfigRequest) error {
	wsID := middlewares.WorkspaceID(c)
	actor := middlewares.UserID(c)
	cfg, err := h.svc.Update(wsID, h.id(c), config.Input{
		Data: req.Body.Data, DisplayName: req.Body.DisplayName, Description: req.Body.Description,
		Mode: req.Body.Mode, Delimiters: req.Body.Delimiters,
	}, &actor)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "config.update", cfg.ID)
	v, err := h.view(cfg)
	if err != nil {
		return c.AbortInternalServerError("failed to read config", err)
	}
	return ok(c, v)
}

type ConfigRevealResponse struct {
	Data map[string]string `json:"data"`
}

// Audited, and gated on app:admin like a secret reveal.
func (h *ConfigHandler) Reveal(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	cfg, err := h.svc.Get(wsID, h.id(c))
	if err != nil {
		return h.mapErr(c, err)
	}
	data, err := h.svc.Data(cfg)
	if err != nil {
		return c.AbortInternalServerError("failed to decrypt config", err)
	}
	h.record(c, wsID, "config.reveal", cfg.ID)
	return ok(c, ConfigRevealResponse{Data: data})
}

type ConfigUsageApp struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

func (h *ConfigHandler) Usage(c *okapi.Context) error {
	apps, err := h.svc.Usage(middlewares.WorkspaceID(c), h.id(c))
	if err != nil {
		return h.mapErr(c, err)
	}
	out := make([]ConfigUsageApp, 0, len(apps))
	for i := range apps {
		out = append(out, ConfigUsageApp{ID: apps[i].ID, Name: apps[i].Name})
	}
	return ok(c, out)
}

func (h *ConfigHandler) Delete(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	if err := h.svc.Delete(wsID, h.id(c)); err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "config.delete", h.id(c))
	return message(c, "config deleted")
}

func (h *ConfigHandler) id(c *okapi.Context) uint {
	id, _ := resolveID(c.Param("configID"), h.svc.IDByUID)
	return id
}

func (h *ConfigHandler) mapErr(c *okapi.Context, err error) error {
	switch {
	case errors.Is(err, config.ErrNotFound):
		return c.AbortNotFound("config not found")
	case errors.Is(err, config.ErrNameTaken):
		return c.AbortWithError(409, err)
	case errors.Is(err, config.ErrInvalidName):
		return c.AbortBadRequest("invalid config name (lowercase letters, digits and - only)")
	case errors.Is(err, config.ErrNoData):
		return c.AbortBadRequest("at least one file is required")
	case errors.Is(err, config.ErrKeyNotFound):
		return c.AbortNotFound("config has no such file")
	case errors.Is(err, config.ErrInUse):
		return c.AbortWithError(409, err)
	default:
		return c.AbortInternalServerError("config operation failed", err)
	}
}

func (h *ConfigHandler) record(c *okapi.Context, wsID uint, action string, id uint) {
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{ActorID: &actor, WorkspaceID: &wsID, Action: action, TargetType: "config", TargetID: strconv.Itoa(int(id)), IP: c.RealIP()})
}
