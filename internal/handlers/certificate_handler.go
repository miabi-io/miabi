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
	"github.com/miabi-io/miabi/internal/services/certificate"
	"github.com/miabi-io/miabi/internal/services/managedcert"
)

// The private key is write-only: accepted on import/replace, never returned.
type CertificateHandler struct {
	svc     *certificate.Service
	managed *managedcert.Service
	audit   *audit.Logger
}

func NewCertificateHandler(svc *certificate.Service, auditLog *audit.Logger) *CertificateHandler {
	return &CertificateHandler{svc: svc, audit: auditLog}
}

func (h *CertificateHandler) SetManaged(m *managedcert.Service) { h.managed = m }

type IssueCertificateRequest struct {
	Body IssueCertificateRequestBody `json:"body"`
}

type IssueCertificateRequestBody struct {
	DomainID        uint   `json:"domain_id" required:"true"`
	Name            string `json:"name,omitempty"` // defaults to the domain name
	IncludeWildcard bool   `json:"include_wildcard"`
	AutoRenew       bool   `json:"auto_renew"`
}

// Issue starts issuing a managed certificate; returns the row in `issuing` state.
func (h *CertificateHandler) Issue(c *okapi.Context, req *IssueCertificateRequest) error {
	if h.managed == nil {
		return c.AbortWithError(501, errors.New("managed certificates are not enabled"))
	}
	wsID := middlewares.WorkspaceID(c)
	cert, err := h.managed.Request(wsID, req.Body.DomainID, req.Body.Name, req.Body.IncludeWildcard, req.Body.AutoRenew)
	if err != nil {
		if a := quotaAbort(c, err); a != nil {
			return a
		}
		switch {
		case errors.Is(err, managedcert.ErrDomainNotFound):
			return c.AbortNotFound("domain not found")
		case errors.Is(err, managedcert.ErrDomainNotVerified), errors.Is(err, managedcert.ErrNoProvider):
			return c.AbortBadRequest(err.Error())
		case errors.Is(err, certificate.ErrNameTaken):
			return c.AbortWithError(409, err)
		default:
			return c.AbortInternalServerError("failed to start issuance", err)
		}
	}
	h.record(c, wsID, "certificate.issue", cert.ID)
	return created(c, cert)
}

// Reissue retries a failed managed certificate or renews an active one now; returns the row in `issuing` state.
func (h *CertificateHandler) Reissue(c *okapi.Context) error {
	if h.managed == nil {
		return c.AbortWithError(501, errors.New("managed certificates are not enabled"))
	}
	wsID := middlewares.WorkspaceID(c)
	cert, err := h.managed.Reissue(wsID, h.id(c))
	if err != nil {
		switch {
		case errors.Is(err, managedcert.ErrDomainNotFound):
			return c.AbortBadRequest("the certificate's domain is no longer in this workspace")
		case errors.Is(err, managedcert.ErrDomainNotVerified), errors.Is(err, managedcert.ErrNoProvider),
			errors.Is(err, managedcert.ErrNamesUnknown), errors.Is(err, certificate.ErrNotManaged):
			return c.AbortBadRequest(err.Error())
		case errors.Is(err, certificate.ErrIssuing):
			return c.AbortWithError(409, err)
		default:
			return h.mapErr(c, err)
		}
	}
	h.record(c, wsID, "certificate.reissue", cert.ID)
	return ok(c, cert)
}

type ImportCertificateRequest struct {
	Body ImportCertificateRequestBody `json:"body"`
}

type ImportCertificateRequestBody struct {
	Name        string `json:"name" required:"true"` // desired unique slug handle
	DisplayName string `json:"display_name"`         // free-text label (defaults to name)
	CertPEM     string `json:"cert_pem" required:"true"`
	KeyPEM      string `json:"key_pem" required:"true"`
}

type ReplaceCertificateRequest struct {
	Body ReplaceCertificateRequestBody `json:"body"`
}

type ReplaceCertificateRequestBody struct {
	Name    string `json:"name"`
	CertPEM string `json:"cert_pem" required:"true"`
	KeyPEM  string `json:"key_pem" required:"true"`
}

type CertificateListRequest struct {
	Host string `query:"host" description:"Only certificates whose SANs match this hostname (wildcards included)"`
}

type CertificateUsageRoute struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

type CertificateUsageDomain struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

func (h *CertificateHandler) List(c *okapi.Context, req *CertificateListRequest) error {
	wsID := middlewares.WorkspaceID(c)
	if req.Host != "" {
		certs, err := h.svc.MatchHost(wsID, req.Host)
		if err != nil {
			return c.AbortInternalServerError("failed to match certificates", err)
		}
		return ok(c, certs)
	}
	certs, err := h.svc.List(wsID)
	if err != nil {
		return c.AbortInternalServerError("failed to list certificates", err)
	}
	return ok(c, certs)
}

func (h *CertificateHandler) Get(c *okapi.Context) error {
	cert, err := h.svc.Get(middlewares.WorkspaceID(c), h.id(c))
	if err != nil {
		return h.mapErr(c, err)
	}
	return ok(c, cert)
}

func (h *CertificateHandler) Usage(c *okapi.Context) error {
	routes, err := h.svc.Usage(middlewares.WorkspaceID(c), h.id(c))
	if err != nil {
		return h.mapErr(c, err)
	}
	out := make([]CertificateUsageRoute, 0, len(routes))
	for i := range routes {
		out = append(out, CertificateUsageRoute{ID: routes[i].ID, Name: routes[i].Name})
	}
	return ok(c, out)
}

func (h *CertificateHandler) UsageDomains(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	if _, err := h.svc.Get(wsID, h.id(c)); err != nil {
		return h.mapErr(c, err)
	}
	domains, err := h.svc.UsageDomains(wsID, h.id(c))
	if err != nil {
		return h.mapErr(c, err)
	}
	out := make([]CertificateUsageDomain, 0, len(domains))
	for i := range domains {
		out = append(out, CertificateUsageDomain{ID: domains[i].ID, Name: domains[i].Name})
	}
	return ok(c, out)
}

func (h *CertificateHandler) Import(c *okapi.Context, req *ImportCertificateRequest) error {
	wsID := middlewares.WorkspaceID(c)
	cert, err := h.svc.Import(wsID, req.Body.Name, req.Body.DisplayName, req.Body.CertPEM, req.Body.KeyPEM)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "certificate.import", cert.ID)
	return created(c, cert)
}

func (h *CertificateHandler) Replace(c *okapi.Context, req *ReplaceCertificateRequest) error {
	wsID := middlewares.WorkspaceID(c)
	cert, err := h.svc.Replace(wsID, h.id(c), req.Body.Name, req.Body.CertPEM, req.Body.KeyPEM)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "certificate.replace", cert.ID)
	return ok(c, cert)
}

func (h *CertificateHandler) Delete(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	if err := h.svc.Delete(wsID, h.id(c)); err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "certificate.delete", h.id(c))
	return message(c, "certificate deleted")
}

func (h *CertificateHandler) id(c *okapi.Context) uint {
	id, _ := strconv.Atoi(c.Param("certID"))
	return uint(id)
}

func (h *CertificateHandler) mapErr(c *okapi.Context, err error) error {
	if a := quotaAbort(c, err); a != nil {
		return a
	}
	switch {
	case errors.Is(err, certificate.ErrNotFound):
		return c.AbortNotFound("certificate not found")
	case errors.Is(err, certificate.ErrNameTaken):
		return c.AbortWithError(409, err)
	case errors.Is(err, certificate.ErrNameRequired):
		return c.AbortBadRequest("a certificate name is required")
	case errors.Is(err, certificate.ErrPEMRequired):
		return c.AbortBadRequest("a certificate and private key are required")
	case errors.Is(err, certificate.ErrInvalidPEM):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, certificate.ErrNoDomains), errors.Is(err, certificate.ErrDomainMismatch):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, certificate.ErrInUse), errors.Is(err, certificate.ErrServesExternalAccess):
		return c.AbortWithError(409, err)
	default:
		return c.AbortInternalServerError("certificate operation failed", err)
	}
}

func (h *CertificateHandler) record(c *okapi.Context, wsID uint, action string, id uint) {
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{ActorID: &actor, WorkspaceID: &wsID, Action: action, TargetType: "certificate", TargetID: strconv.Itoa(int(id)), IP: c.RealIP()})
}
