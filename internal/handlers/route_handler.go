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
	"strings"
	"time"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/proxy"
	"github.com/miabi-io/miabi/internal/services/analytics"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/route"
)

type RouteHandler struct {
	svc          *route.Service
	audit        *audit.Logger
	stats        RouteStatsReader
	statsEnabled bool
}

type RouteStatsReader interface {
	RouteRange(workspaceID uint, routeName string, since, until time.Time) ([]models.AnalyticsRollup, error)
}

// WithStats wires the Flow tab's live overlay; without it, or with analytics off, stats report enabled: false.
func (h *RouteHandler) WithStats(r RouteStatsReader, enabled bool) *RouteHandler {
	h.stats, h.statsEnabled = r, enabled
	return h
}

const maxRouteStatsWindow = 24 * time.Hour

type RouteStatsRequest struct {
	Range string `query:"range" default:"15m" description:"Window ending at the last complete minute: a Go duration (15m, 1h) or days (1d); capped at 24h, unparsable values fall back to 15m"`
}

func (h *RouteHandler) Stats(c *okapi.Context, req *RouteStatsRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid route id")
	}
	wsID := middlewares.WorkspaceID(c)
	rt, err := h.svc.Get(wsID, id)
	if err != nil {
		return c.AbortNotFound("route not found")
	}
	window := parseRange(req.Range, 15*time.Minute)
	if window > maxRouteStatsWindow {
		window = maxRouteStatsWindow
	}
	// The minute in progress is not flushed yet; ending before it keeps the last point from reading as a drop.
	until := time.Now().UTC().Truncate(time.Minute)
	since := until.Add(-window)
	if h.stats == nil || !h.statsEnabled {
		return ok(c, analytics.RouteStats{Range: analytics.Window{Since: since, Until: until}})
	}
	rows, err := h.stats.RouteRange(wsID, proxy.GomaName(wsID, rt.Name), since, until)
	if err != nil {
		return c.AbortInternalServerError("failed to read route traffic", err)
	}
	return ok(c, analytics.BuildRouteStats(rows, since, until))
}

func NewRouteHandler(svc *route.Service, auditLog *audit.Logger) *RouteHandler {
	return &RouteHandler{svc: svc, audit: auditLog}
}

type CreateRouteRequest struct {
	Body CreateRouteRequestBody `json:"body"`
}

type CreateRouteRequestBody struct {
	Name              string                   `json:"name" required:"true"` // unique slug handle (Goma route name)
	DisplayName       string                   `json:"display_name"`         // free-text label (defaults to name)
	ApplicationID     uint                     `json:"application_id" required:"true"`
	Path              string                   `json:"path"`
	Hosts             []string                 `json:"hosts"`
	Methods           []string                 `json:"methods"`
	Middlewares       []string                 `json:"middlewares"`
	Rewrite           string                   `json:"rewrite"`
	TargetPort        int                      `json:"target_port"`
	TLSMode           string                   `json:"tls_mode" enum:"none,acme,custom"`
	AdvancedConfig    string                   `json:"advanced_config"`
	CertificateID     *uint                    `json:"certificate_id"`
	Enabled           *bool                    `json:"enabled"`
	ExploitProtection *bool                    `json:"exploit_protection"`
	Maintenance       *models.RouteMaintenance `json:"maintenance"`
}

type UpdateRouteRequest struct {
	Body UpdateRouteRequestBody `json:"body"`
}

type UpdateRouteRequestBody struct {
	Name              string                   `json:"name"`
	Path              string                   `json:"path"`
	Hosts             []string                 `json:"hosts"`
	Methods           []string                 `json:"methods"`
	Middlewares       []string                 `json:"middlewares"`
	Rewrite           string                   `json:"rewrite"`
	TargetPort        int                      `json:"target_port"`
	TLSMode           string                   `json:"tls_mode" enum:"none,acme,custom"`
	AdvancedConfig    string                   `json:"advanced_config"`
	CertificateID     *uint                    `json:"certificate_id"`
	Enabled           *bool                    `json:"enabled"`
	ExploitProtection *bool                    `json:"exploit_protection"`
	Maintenance       *models.RouteMaintenance `json:"maintenance"`
}

func (h *RouteHandler) Create(c *okapi.Context, req *CreateRouteRequest) error {
	wsID := middlewares.WorkspaceID(c)
	rt, err := h.svc.Create(c.Request().Context(), wsID, route.Input{
		Name: req.Body.Name, DisplayName: req.Body.DisplayName, ApplicationID: req.Body.ApplicationID, Path: req.Body.Path,
		Hosts: req.Body.Hosts, Methods: req.Body.Methods, Middlewares: req.Body.Middlewares,
		Rewrite: req.Body.Rewrite, TargetPort: req.Body.TargetPort, TLSMode: models.RouteTLSMode(req.Body.TLSMode),
		AdvancedConfig: req.Body.AdvancedConfig, CertificateID: req.Body.CertificateID,
		Enabled:           req.Body.Enabled,
		ExploitProtection: req.Body.ExploitProtection, Maintenance: req.Body.Maintenance,
	})
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "route.create", rt.ID)
	return created(c, rt)
}

type RouteListRequest struct {
	ApplicationID uint `query:"application_id" description:"Only routes of this application; omit or 0 for every route in the workspace"`
}

func (h *RouteHandler) List(c *okapi.Context, req *RouteListRequest) error {
	wsID := middlewares.WorkspaceID(c)
	if req.ApplicationID != 0 {
		routes, err := h.svc.ListByApp(wsID, req.ApplicationID)
		if err != nil {
			return c.AbortInternalServerError("failed to list routes", err)
		}
		return ok(c, routes)
	}
	routes, err := h.svc.List(wsID)
	if err != nil {
		return c.AbortInternalServerError("failed to list routes", err)
	}
	return ok(c, routes)
}

func (h *RouteHandler) Get(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid route id")
	}
	rt, err := h.svc.Get(middlewares.WorkspaceID(c), id)
	if err != nil {
		return c.AbortNotFound("route not found")
	}
	return ok(c, rt)
}

func (h *RouteHandler) Flow(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid route id")
	}
	f, err := h.svc.Flow(c.Request().Context(), middlewares.WorkspaceID(c), id)
	if err != nil {
		return h.mapErr(c, err)
	}
	return ok(c, f)
}

// The body may carry real credentials, so it is never logged, stored or audited.
type TraceRouteRequest struct {
	Body route.TraceRequest `json:"body"`
}

func (h *RouteHandler) Trace(c *okapi.Context, req *TraceRouteRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid route id")
	}
	if strings.TrimSpace(req.Body.Path) == "" {
		return c.AbortBadRequest("path is required")
	}
	t, err := h.svc.Trace(c.Request().Context(), middlewares.WorkspaceID(c), id, req.Body)
	if err != nil {
		return h.mapErr(c, err)
	}
	return ok(c, t)
}

func (h *RouteHandler) Update(c *okapi.Context, req *UpdateRouteRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid route id")
	}
	wsID := middlewares.WorkspaceID(c)
	if h.guardGenerated(c, wsID, id) {
		return nil // 409 already written
	}
	rt, err := h.svc.Update(c.Request().Context(), wsID, id, route.Input{
		Name: req.Body.Name, Path: req.Body.Path, Hosts: req.Body.Hosts, Methods: req.Body.Methods,
		Middlewares: req.Body.Middlewares, Rewrite: req.Body.Rewrite, TargetPort: req.Body.TargetPort,
		TLSMode: models.RouteTLSMode(req.Body.TLSMode), AdvancedConfig: req.Body.AdvancedConfig,
		CertificateID: req.Body.CertificateID, Enabled: req.Body.Enabled,
		ExploitProtection: req.Body.ExploitProtection,
		Maintenance:       req.Body.Maintenance,
	})
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "route.update", rt.ID)
	return ok(c, rt)
}

type SetRouteEnabledRequest struct {
	Body SetRouteEnabledRequestBody `json:"body"`
}

type SetRouteEnabledRequestBody struct {
	Enabled bool `json:"enabled"`
}

func (h *RouteHandler) SetEnabled(c *okapi.Context, req *SetRouteEnabledRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid route id")
	}
	wsID := middlewares.WorkspaceID(c)
	if h.guardGenerated(c, wsID, id) {
		return nil // 409 already written
	}
	rt, err := h.svc.SetEnabled(c.Request().Context(), wsID, id, req.Body.Enabled)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "route.update", rt.ID)
	return ok(c, rt)
}

type SetRouteSecurityRequest struct {
	Body SetRouteSecurityRequestBody `json:"body"`
}

type SetRouteSecurityRequestBody struct {
	ExploitProtection *bool `json:"exploit_protection"`
}

func (h *RouteHandler) SetSecurity(c *okapi.Context, req *SetRouteSecurityRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid route id")
	}
	wsID := middlewares.WorkspaceID(c)
	rt, err := h.svc.SetSecurity(c.Request().Context(), wsID, id, req.Body.ExploitProtection)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "route.update", rt.ID)
	return ok(c, rt)
}

type SetRouteMaintenanceRequest struct {
	Body SetRouteMaintenanceRequestBody `json:"body"`
}

type SetRouteMaintenanceRequestBody struct {
	Enabled    bool   `json:"enabled"`
	StatusCode int    `json:"status_code"`
	Message    string `json:"message"`
	HTML       string `json:"html"`
}

func (h *RouteHandler) SetMaintenance(c *okapi.Context, req *SetRouteMaintenanceRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid route id")
	}
	wsID := middlewares.WorkspaceID(c)
	rt, err := h.svc.SetMaintenance(c.Request().Context(), wsID, id, models.RouteMaintenance{
		Enabled: req.Body.Enabled, StatusCode: req.Body.StatusCode, Message: req.Body.Message, HTML: req.Body.HTML,
	})
	if err != nil {
		return h.mapErr(c, err)
	}
	action := "route.maintenance.off"
	if rt.Maintenance.Enabled {
		action = "route.maintenance.on"
	}
	h.record(c, wsID, action, rt.ID)
	return ok(c, rt)
}

// AttachRouteMiddlewareRequest names a workspace middleware to attach to a route.
type AttachRouteMiddlewareRequest struct {
	Body AttachRouteMiddlewareRequestBody `json:"body"`
}

type AttachRouteMiddlewareRequestBody struct {
	Name string `json:"name" required:"true"`
}

// Unlike Update it allows generated routes, so users can secure auto-generated routes without editing them.
func (h *RouteHandler) AttachMiddleware(c *okapi.Context, req *AttachRouteMiddlewareRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid route id")
	}
	wsID := middlewares.WorkspaceID(c)
	rt, err := h.svc.AttachMiddleware(c.Request().Context(), wsID, id, req.Body.Name)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "route.update", rt.ID)
	return ok(c, rt)
}

// SetRouteMiddlewaresRequest carries the whole chain, in execution order.
type SetRouteMiddlewaresRequest struct {
	Body SetRouteMiddlewaresRequestBody `json:"body"`
}

type SetRouteMiddlewaresRequestBody struct {
	Middlewares []string `json:"middlewares"`
}

// The gateway runs middlewares in array order, so this is the ordering control.
func (h *RouteHandler) SetMiddlewares(c *okapi.Context, req *SetRouteMiddlewaresRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid route id")
	}
	wsID := middlewares.WorkspaceID(c)
	rt, err := h.svc.SetMiddlewares(c.Request().Context(), wsID, id, req.Body.Middlewares)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "route.update", rt.ID)
	return ok(c, rt)
}

func (h *RouteHandler) DetachMiddleware(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid route id")
	}
	wsID := middlewares.WorkspaceID(c)
	rt, err := h.svc.DetachMiddleware(c.Request().Context(), wsID, id, c.Param("name"))
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "route.update", rt.ID)
	return ok(c, rt)
}

func (h *RouteHandler) Delete(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid route id")
	}
	wsID := middlewares.WorkspaceID(c)
	if h.guardGenerated(c, wsID, id) {
		return nil // 409 already written
	}
	if err := h.svc.Delete(c.Request().Context(), wsID, id); err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "route.delete", id)
	return message(c, "route deleted")
}

// Writes a 409 and returns true when blocked; a failed lookup is ignored so the op surfaces its own 404.
func (h *RouteHandler) guardGenerated(c *okapi.Context, wsID, id uint) bool {
	rt, err := h.svc.Get(wsID, id)
	if err != nil {
		return false
	}
	if rt.Generated {
		_ = c.AbortWithError(409, errors.New("this route is auto-generated for external access; manage it from the application's External Access"))
		return true
	}
	return false
}

func (h *RouteHandler) id(c *okapi.Context) (uint, error) {
	id, err := resolveID(c.Param("routeID"), h.svc.IDByUID)
	if err != nil {
		return 0, errors.New("invalid route id")
	}
	return id, nil
}

func (h *RouteHandler) appID(c *okapi.Context) (uint, error) {
	id, err := appParamInt(c)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid application id")
	}
	return uint(id), nil
}

func (h *RouteHandler) ExternalAccess(c *okapi.Context) error {
	appID, err := h.appID(c)
	if err != nil {
		return c.AbortBadRequest("invalid application id")
	}
	out, err := h.svc.GetExternalAccess(middlewares.WorkspaceID(c), appID)
	if err != nil {
		return h.mapErr(c, err)
	}
	return ok(c, out)
}

// SetExternalAccessRequest selects which container ports to expose externally.
type SetExternalAccessRequest struct {
	Body SetExternalAccessRequestBody `json:"body"`
}

type SetExternalAccessRequestBody struct {
	Ports []int `json:"ports"`
}

func (h *RouteHandler) SetExternalAccess(c *okapi.Context, req *SetExternalAccessRequest) error {
	appID, err := h.appID(c)
	if err != nil {
		return c.AbortBadRequest("invalid application id")
	}
	wsID := middlewares.WorkspaceID(c)
	out, err := h.svc.SetExternalAccess(c.Request().Context(), wsID, appID, req.Body.Ports)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "route.external_access", appID)
	return ok(c, out)
}

func (h *RouteHandler) record(c *okapi.Context, wsID uint, action string, id uint) {
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{ActorID: &actor, WorkspaceID: &wsID, Action: action, TargetType: "route", TargetID: strconv.Itoa(int(id)), IP: c.RealIP()})
}

func (h *RouteHandler) mapErr(c *okapi.Context, err error) error {
	var routed *models.RoutedCapabilityError
	switch {
	case errors.As(err, &routed):
		return c.AbortWithError(409, err)
	case errors.Is(err, route.ErrNameTaken), errors.Is(err, route.ErrHostTaken):
		return c.AbortWithError(409, err)
	case errors.Is(err, route.ErrNameRequired), errors.Is(err, route.ErrInvalidName), errors.Is(err, route.ErrCertRequired), errors.Is(err, route.ErrCertNotFound), errors.Is(err, route.ErrInvalidYAML), errors.Is(err, route.ErrDomainNotRegistered), errors.Is(err, route.ErrDomainBanned), errors.Is(err, route.ErrAdvancedTLSCert):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, route.ErrAppRequired), errors.Is(err, route.ErrExternalAccessDisabled), errors.Is(err, route.ErrMiddlewareRequired):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, route.ErrHostRequired), errors.Is(err, route.ErrAdvancedReservedKey), errors.Is(err, route.ErrAdvancedUnknownKey):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, route.ErrMiddlewareDuplicate), errors.Is(err, route.ErrMaintenanceStatus), errors.Is(err, route.ErrMaintenanceMessage), errors.Is(err, route.ErrMaintenanceHTML):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, route.ErrMiddlewareNotFound):
		return c.AbortNotFound(err.Error())
	case errors.Is(err, route.ErrNotFound):
		return c.AbortNotFound("route not found")
	default:
		return c.AbortInternalServerError("route operation failed", err)
	}
}
