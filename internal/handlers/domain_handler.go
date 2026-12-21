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

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/dnsprovider"
	"github.com/miabi-io/miabi/internal/services/domain"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

// DomainHandler exposes workspace-owned domain CRUD and DNS verification.
type DomainHandler struct {
	svc    *domain.Service
	routes *repositories.RouteRepository
	audit  *audit.Logger
}

func NewDomainHandler(svc *domain.Service, routes *repositories.RouteRepository, auditLog *audit.Logger) *DomainHandler {
	return &DomainHandler{svc: svc, routes: routes, audit: auditLog}
}

type CreateDomainRequest struct {
	Body CreateDomainRequestBody `json:"body"`
}

type CreateDomainRequestBody struct {
	Name     string `json:"name" required:"true"`
	TLSMode  string `json:"tls_mode" enum:"acme,custom" default:"acme"`
	Wildcard bool   `json:"wildcard"`
}

type UpdateDomainRequest struct {
	Body UpdateDomainRequestBody `json:"body"`
}

type UpdateDomainRequestBody struct {
	Name     string `json:"name"`
	TLSMode  string `json:"tls_mode" enum:"acme,custom"`
	Wildcard bool   `json:"wildcard"`
}

type DomainView struct {
	*models.Domain
	ChallengeHost  string `json:"challenge_host"`
	ChallengeValue string `json:"challenge_value"`
	Automated      bool   `json:"automated"`
}

type DomainRoute struct {
	ID           uint               `json:"id"`
	Name         string             `json:"name"`
	Hosts        []string           `json:"hosts"`
	Status       models.RouteStatus `json:"status"`
	StatusReason string             `json:"status_reason,omitempty"`
	Enabled      bool               `json:"enabled"`
}

type DomainDetail struct {
	DomainView
	Routes []DomainRoute `json:"routes"`
}

func (h *DomainHandler) dependentRoutes(d *models.Domain) []DomainRoute {
	out := []DomainRoute{}
	if h.routes == nil {
		return out
	}
	routes, err := h.routes.ListByWorkspace(d.WorkspaceID)
	if err != nil {
		return out
	}
	name := strings.ToLower(d.Name)
	for i := range routes {
		rt := &routes[i]
		if !routeHostsUnder(rt.Hosts, name) {
			continue
		}
		out = append(out, DomainRoute{
			ID: rt.ID, Name: rt.Name, Hosts: rt.Hosts, Status: rt.Status,
			StatusReason: rt.StatusReason, Enabled: rt.Enabled,
		})
	}
	return out
}

func view(d *models.Domain) DomainView {
	return DomainView{
		Domain: d, ChallengeHost: d.ChallengeHost(), ChallengeValue: d.ChallengeValue(),
		Automated: d.DNSProviderID != nil,
	}
}

type ListDomainsRequest struct {
	Sort string `query:"sort" enum:"name,-name,verified,-verified,created_at,-created_at" description:"Order by this field, - prefixed for descending; absent keeps name order"`
}

func (h *DomainHandler) List(c *okapi.Context, req *ListDomainsRequest) error {
	items, err := h.svc.List(middlewares.WorkspaceID(c))
	if err != nil {
		return c.AbortInternalServerError("failed to list domains", err)
	}
	out := make([]DomainView, 0, len(items))
	for i := range items {
		out = append(out, view(&items[i]))
	}
	if !sortList(c, out, req.Sort, domainSortFields) {
		return nil
	}
	return ok(c, out)
}

func (h *DomainHandler) Create(c *okapi.Context, req *CreateDomainRequest) error {
	wsID := middlewares.WorkspaceID(c)
	d, err := h.svc.Create(wsID, domain.Input{
		Name: req.Body.Name, TLSMode: models.DomainTLSMode(req.Body.TLSMode), Wildcard: req.Body.Wildcard,
	})
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "domain.create", d.ID)
	return created(c, view(d))
}

func (h *DomainHandler) Get(c *okapi.Context) error {
	id, err := uintParam(c, "domainID")
	if err != nil {
		return c.AbortBadRequest("invalid domain id")
	}
	d, err := h.svc.Get(middlewares.WorkspaceID(c), id)
	if err != nil {
		return c.AbortNotFound("domain not found")
	}
	return ok(c, DomainDetail{DomainView: view(d), Routes: h.dependentRoutes(d)})
}

func (h *DomainHandler) Update(c *okapi.Context, req *UpdateDomainRequest) error {
	id, err := uintParam(c, "domainID")
	if err != nil {
		return c.AbortBadRequest("invalid domain id")
	}
	wsID := middlewares.WorkspaceID(c)
	d, err := h.svc.Update(wsID, id, domain.Input{
		Name: req.Body.Name, TLSMode: models.DomainTLSMode(req.Body.TLSMode), Wildcard: req.Body.Wildcard,
	})
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "domain.update", d.ID)
	return ok(c, view(d))
}

func (h *DomainHandler) Delete(c *okapi.Context) error {
	id, err := uintParam(c, "domainID")
	if err != nil {
		return c.AbortBadRequest("invalid domain id")
	}
	wsID := middlewares.WorkspaceID(c)
	if err := h.svc.Delete(c.Request().Context(), wsID, id); err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "domain.delete", id)
	return message(c, "domain deleted")
}

// SetDNSProviderRequest links (or, with null, unlinks) a DNS provider to a domain.
type SetDNSProviderRequest struct {
	Body SetDNSProviderRequestBody `json:"body"`
}

type SetDNSProviderRequestBody struct {
	DNSProviderID *uint `json:"dns_provider_id"` // null = revert to manual
}

// SetDNSProvider connects a DNS provider to a domain (or clears it).
func (h *DomainHandler) SetDNSProvider(c *okapi.Context, req *SetDNSProviderRequest) error {
	id, err := uintParam(c, "domainID")
	if err != nil {
		return c.AbortBadRequest("invalid domain id")
	}
	wsID := middlewares.WorkspaceID(c)
	d, err := h.svc.SetDNSProvider(wsID, id, req.Body.DNSProviderID)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "domain.set_dns_provider", id)
	return ok(c, view(d))
}

type SetDomainCertificateRequest struct {
	Body SetDomainCertificateRequestBody `json:"body"`
}

type SetDomainCertificateRequestBody struct {
	CertificateID *uint `json:"certificate_id" description:"The certificate routes under the domain serve; null detaches it"`
}

func (h *DomainHandler) SetCertificate(c *okapi.Context, req *SetDomainCertificateRequest) error {
	id, err := uintParam(c, "domainID")
	if err != nil {
		return c.AbortBadRequest("invalid domain id")
	}
	wsID := middlewares.WorkspaceID(c)
	d, err := h.svc.SetCertificate(c.Request().Context(), wsID, id, req.Body.CertificateID)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "domain.certificate", id)
	return ok(c, view(d))
}

// Verify checks the domain's ownership TXT record.
func (h *DomainHandler) Verify(c *okapi.Context) error {
	id, err := uintParam(c, "domainID")
	if err != nil {
		return c.AbortBadRequest("invalid domain id")
	}
	wsID := middlewares.WorkspaceID(c)
	d, err := h.svc.Verify(c.Request().Context(), wsID, id)
	if err != nil {
		if errors.Is(err, domain.ErrVerificationFailed) || errors.Is(err, domain.ErrDomainBanned) {
			return c.AbortWithError(409, err)
		}
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "domain.verify", id)
	return ok(c, view(d))
}

func (h *DomainHandler) record(c *okapi.Context, wsID uint, action string, id uint) {
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{ActorID: &actor, WorkspaceID: &wsID, Action: action,
		TargetType: "domain", TargetID: strconv.Itoa(int(id)), IP: c.RealIP()})
}

func (h *DomainHandler) mapErr(c *okapi.Context, err error) error {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return c.AbortNotFound("domain not found")
	case errors.Is(err, domain.ErrNameTaken), errors.Is(err, domain.ErrDomainClaimed):
		return c.AbortWithError(409, err)
	case errors.Is(err, domain.ErrNameRequired), errors.Is(err, domain.ErrInvalidName), errors.Is(err, domain.ErrNameImmutable):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, domain.ErrChallengeOnlyProvider):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, domain.ErrProviderNotFound), errors.Is(err, domain.ErrCertificateNotFound):
		return c.AbortNotFound(err.Error())
	case errors.Is(err, domain.ErrCertificateMismatch):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, dnsprovider.ErrConflict):
		return c.AbortWithError(409, err)
	default:
		return c.AbortInternalServerError("domain operation failed", err)
	}
}
