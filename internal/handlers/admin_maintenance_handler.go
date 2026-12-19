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
	"time"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/maintenance"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/gorm"
)

type AdminMaintenanceHandler struct {
	svc    *maintenance.Service
	db     *gorm.DB
	queues maintenance.QueueInspector
	users  *repositories.UserRepository
}

func NewAdminMaintenanceHandler(svc *maintenance.Service, db *gorm.DB, queues maintenance.QueueInspector, users *repositories.UserRepository) *AdminMaintenanceHandler {
	return &AdminMaintenanceHandler{svc: svc, db: db, queues: queues, users: users}
}

type maintenanceBody struct {
	Level         string   `json:"level" enum:"read_only,full" required:"true"`
	Message       string   `json:"message" maxLength:"500"`
	Reason        string   `json:"reason" maxLength:"1000"`
	StartsAt      string   `json:"starts_at"` // RFC3339; empty or past starts now
	EndsAt        string   `json:"ends_at"`   // RFC3339; empty is open-ended
	PauseWork     bool     `json:"pause_work"`
	NoticeMinutes int      `json:"notice_minutes" min:"0" max:"10080"`
	AllowIPs      []string `json:"allow_ips"`
	Source        string   `json:"source" enum:"console,cli"`
}

type StartMaintenanceRequest struct {
	Body maintenanceBody `json:"body"`
}

type UpdateMaintenanceRequest struct {
	Body maintenanceBody `json:"body"`
}

type MaintenanceHistoryRequest struct {
	Page int `query:"page" default:"0"`
	Size int `query:"size" default:"20"`
}

func (h *AdminMaintenanceHandler) State(c *okapi.Context) error {
	return ok(c, h.svc.Current())
}

func (h *AdminMaintenanceHandler) History(c *okapi.Context, req *MaintenanceHistoryRequest) error {
	page, size, offset := normalizePageParams(req.Page, req.Size)
	rows, total, err := h.svc.History(offset, size)
	if err != nil {
		return c.AbortInternalServerError("failed to list maintenance windows", err)
	}
	return paginated(c, rows, total, page, size)
}

func (h *AdminMaintenanceHandler) Preflight(c *okapi.Context) error {
	p, err := maintenance.BuildPreflight(h.db, h.queues, time.Now().UTC())
	if err != nil {
		return c.AbortInternalServerError("failed to run the pre-flight checks", err)
	}
	return ok(c, p)
}

func (h *AdminMaintenanceHandler) Start(c *okapi.Context, req *StartMaintenanceRequest) error {
	in, err := maintenanceInput(req.Body)
	if err != nil {
		return c.AbortBadRequest(err.Error())
	}
	w, err := h.svc.Start(c.Request().Context(), in, h.actor(c))
	if err != nil {
		return maintenanceAbort(c, err)
	}
	return created(c, w)
}

func (h *AdminMaintenanceHandler) Update(c *okapi.Context, req *UpdateMaintenanceRequest) error {
	id, err := uintParam(c, "id")
	if err != nil {
		return c.AbortBadRequest("invalid id")
	}
	in, err := maintenanceInput(req.Body)
	if err != nil {
		return c.AbortBadRequest(err.Error())
	}
	w, err := h.svc.Update(c.Request().Context(), id, in, h.actor(c))
	if err != nil {
		return maintenanceAbort(c, err)
	}
	return ok(c, w)
}

func (h *AdminMaintenanceHandler) End(c *okapi.Context) error {
	id, err := uintParam(c, "id")
	if err != nil {
		return c.AbortBadRequest("invalid id")
	}
	w, err := h.svc.End(c.Request().Context(), id, h.actor(c))
	if err != nil {
		return maintenanceAbort(c, err)
	}
	return ok(c, w)
}

func (h *AdminMaintenanceHandler) actor(c *okapi.Context) maintenance.Actor {
	a := maintenance.Actor{ID: middlewares.UserID(c), IP: c.RealIP()}
	if u, err := h.users.FindByID(a.ID); err == nil && u != nil {
		a.Name = u.Name
		if a.Name == "" {
			a.Name = u.Email
		}
	}
	return a
}

func maintenanceInput(b maintenanceBody) (maintenance.Input, error) {
	startsAt, err := parseOptionalTime(b.StartsAt)
	if err != nil {
		return maintenance.Input{}, errors.New("starts_at must be an RFC3339 timestamp")
	}
	endsAt, err := parseOptionalTime(b.EndsAt)
	if err != nil {
		return maintenance.Input{}, errors.New("ends_at must be an RFC3339 timestamp")
	}
	return maintenance.Input{
		Level: models.MaintenanceLevel(b.Level), Message: b.Message, Reason: b.Reason,
		StartsAt: startsAt, EndsAt: endsAt, PauseWork: b.PauseWork,
		NoticeMinutes: b.NoticeMinutes, AllowIPs: b.AllowIPs, Source: models.MaintenanceSource(orStr(b.Source, string(models.MaintenanceSourceConsole))),
	}, nil
}

func maintenanceAbort(c *okapi.Context, err error) error {
	var gate interface{ Status() int }
	if errors.As(err, &gate) {
		return c.AbortWithError(gate.Status(), err)
	}
	var me *maintenance.Error
	if !errors.As(err, &me) {
		return c.AbortInternalServerError("maintenance change failed", err)
	}
	switch {
	case errors.Is(err, maintenance.ErrNotFound):
		return c.AbortWithError(http.StatusNotFound, err)
	case errors.Is(err, maintenance.ErrPinned), errors.Is(err, maintenance.ErrOverlap), errors.Is(err, maintenance.ErrEnded):
		return c.AbortWithError(http.StatusConflict, err)
	}
	return c.AbortWithError(http.StatusBadRequest, err)
}
