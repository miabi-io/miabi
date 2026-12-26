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
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/portbinding"
)

type PortBindingHandler struct {
	svc   *portbinding.Service
	audit *audit.Logger
}

func NewPortBindingHandler(svc *portbinding.Service, auditLog *audit.Logger) *PortBindingHandler {
	return &PortBindingHandler{svc: svc, audit: auditLog}
}

type RequestPortBindingRequest struct {
	Body RequestPortBindingRequestBody `json:"body"`
}

type RequestPortBindingRequestBody struct {
	ApplicationID uint   `json:"application_id" required:"true"`
	ContainerPort int    `json:"container_port" required:"true" min:"1" max:"65535"`
	Protocol      string `json:"protocol" enum:"tcp,udp"`
	HostPort      int    `json:"host_port" required:"true" min:"1" max:"65535"`
}

type ReviewPortBindingRequest struct {
	Body ReviewPortBindingRequestBody `json:"body"`
}

type ReviewPortBindingRequestBody struct {
	Note string `json:"note"`
}

func (h *PortBindingHandler) Request(c *okapi.Context, req *RequestPortBindingRequest) error {
	wsID := middlewares.WorkspaceID(c)
	b, err := h.svc.Request(wsID, middlewares.UserID(c), portbinding.RequestInput{
		ApplicationID: req.Body.ApplicationID, ContainerPort: req.Body.ContainerPort,
		Protocol: req.Body.Protocol, HostPort: req.Body.HostPort,
	})
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, &wsID, "port_binding.request", b.ID)
	return created(c, b)
}

type PortBindingSuggestRequest struct {
	ApplicationID uint   `query:"application_id" required:"true" description:"Application whose node is searched for a free port"`
	Preferred     int    `query:"preferred" description:"Port to try first; outside the allowed range the scan starts at its lower bound"`
	Protocol      string `query:"protocol" default:"tcp" description:"udp, or tcp for any other value"`
}

type PortBindingSuggestion struct {
	HostPort int `json:"host_port"`
}

func (h *PortBindingHandler) Suggest(c *okapi.Context, req *PortBindingSuggestRequest) error {
	wsID := middlewares.WorkspaceID(c)
	if req.ApplicationID == 0 {
		return c.AbortBadRequest("application_id is required")
	}
	port, err := h.svc.SuggestHostPort(wsID, req.ApplicationID, req.Protocol, req.Preferred)
	if err != nil {
		return h.mapErr(c, err)
	}
	if port == 0 {
		return c.AbortWithError(409, errors.New("no free host port available in the allowed range"))
	}
	return ok(c, PortBindingSuggestion{HostPort: port})
}

type PortBindingListRequest struct {
	ApplicationID uint `query:"application_id" description:"Only bindings of this application; omit or 0 for every binding in the workspace"`
}

type PortBindingAdminListRequest struct {
	Status models.PortBindingStatus `query:"status" default:"pending" description:"Review state to list: pending, approved or rejected"`
}

func (h *PortBindingHandler) List(c *okapi.Context, req *PortBindingListRequest) error {
	wsID := middlewares.WorkspaceID(c)
	if req.ApplicationID != 0 {
		list, err := h.svc.ListByApp(wsID, req.ApplicationID)
		if err != nil {
			return c.AbortInternalServerError("failed to list port bindings", err)
		}
		return ok(c, list)
	}
	list, err := h.svc.ListByWorkspace(wsID)
	if err != nil {
		return c.AbortInternalServerError("failed to list port bindings", err)
	}
	return ok(c, list)
}

func (h *PortBindingHandler) Cancel(c *okapi.Context) error {
	id, err := bindingID(c)
	if err != nil {
		return c.AbortBadRequest("invalid binding id")
	}
	wsID := middlewares.WorkspaceID(c)
	if err := h.svc.Cancel(wsID, id); err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, &wsID, "port_binding.cancel", id)
	return message(c, "port binding cancelled")
}

func (h *PortBindingHandler) AdminList(c *okapi.Context, req *PortBindingAdminListRequest) error {
	status := req.Status
	if status == "" {
		status = models.PortBindingPending
	}
	list, err := h.svc.ListByStatus(status)
	if err != nil {
		return c.AbortInternalServerError("failed to list port bindings", err)
	}
	return ok(c, list)
}

func (h *PortBindingHandler) AdminOverview(c *okapi.Context) error {
	ov, err := h.svc.Overview()
	if err != nil {
		return c.AbortInternalServerError("failed to build the port overview", err)
	}
	return ok(c, ov)
}

func (h *PortBindingHandler) Approve(c *okapi.Context, req *ReviewPortBindingRequest) error {
	id, err := bindingID(c)
	if err != nil {
		return c.AbortBadRequest("invalid binding id")
	}
	b, err := h.svc.Approve(id, middlewares.UserID(c), req.Body.Note)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, &b.WorkspaceID, "port_binding.approve", b.ID)
	return ok(c, b)
}

func (h *PortBindingHandler) Reject(c *okapi.Context, req *ReviewPortBindingRequest) error {
	id, err := bindingID(c)
	if err != nil {
		return c.AbortBadRequest("invalid binding id")
	}
	b, err := h.svc.Reject(id, middlewares.UserID(c), req.Body.Note)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, &b.WorkspaceID, "port_binding.reject", b.ID)
	return ok(c, b)
}

func bindingID(c *okapi.Context) (uint, error) {
	id, err := strconv.Atoi(c.Param("bindingID"))
	if err != nil || id <= 0 {
		return 0, errors.New("invalid binding id")
	}
	return uint(id), nil
}

func (h *PortBindingHandler) record(c *okapi.Context, wsID *uint, action string, id uint) {
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{ActorID: &actor, WorkspaceID: wsID, Action: action, TargetType: "port_binding", TargetID: strconv.Itoa(int(id)), IP: c.RealIP()})
}

func (h *PortBindingHandler) mapErr(c *okapi.Context, err error) error {
	switch {
	case errors.Is(err, portbinding.ErrPolicyDenied):
		return c.AbortForbidden(err.Error())
	case errors.Is(err, portbinding.ErrHostPortTaken):
		return c.AbortWithError(409, err)
	case errors.Is(err, portbinding.ErrPortNotExposed), errors.Is(err, portbinding.ErrAppReplicated), errors.Is(err, portbinding.ErrHostPortRange), errors.Is(err, portbinding.ErrNotPending):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, portbinding.ErrAppRequired):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, portbinding.ErrNotFound):
		return c.AbortNotFound("port binding not found")
	default:
		return c.AbortInternalServerError("port binding operation failed", err)
	}
}
