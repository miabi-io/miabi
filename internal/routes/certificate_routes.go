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

package routes

import (
	"net/http"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/dto"
	"github.com/miabi-io/miabi/internal/handlers"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
)

func (r *Router) certificateRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Certificates", Description: "TLS certificates: imported (bring your own) or issued by Miabi through a DNS provider."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/certificates"

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.certificate.List),
			Summary:     "List certificates (metadata; ?host= filters by SAN match)",
			Request:     &handlers.CertificateListRequest{},
			Response:    &dto.Response[[]models.Certificate]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.certificate.Import),
			Summary:       "Import a certificate (parsed + validated)",
			Request:       &handlers.ImportCertificateRequest{},
			Response:      &dto.Response[models.Certificate]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:        http.MethodPost,
			Path:          base + "/issue",
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.certificate.Issue),
			Summary:       "Issue a managed certificate via ACME DNS-01",
			Request:       &handlers.IssueCertificateRequest{},
			Response:      &dto.Response[models.Certificate]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{certID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.certificate.Get,
			Summary:     "Get a certificate (metadata)",
			Response:    &dto.Response[models.Certificate]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{certID}/reissue",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.certificate.Reissue,
			Summary:     "Retry or renew a managed certificate through its domain's DNS provider",
			Response:    &dto.Response[models.Certificate]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{certID}/usage",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.certificate.Usage,
			Summary:     "List routes referencing a certificate",
			Response:    &dto.Response[[]handlers.CertificateUsageRoute]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{certID}/usage/domains",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.certificate.UsageDomains,
			Summary:     "List domains serving a certificate to their routes",
			Response:    &dto.Response[[]handlers.CertificateUsageDomain]{},
		},
		{
			Method:      http.MethodPut,
			Path:        base + "/{certID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.certificate.Replace),
			Summary:     "Replace a certificate (renewal)",
			Request:     &handlers.ReplaceCertificateRequest{},
			Response:    &dto.Response[models.Certificate]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{certID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.certificate.Delete,
			Summary:     "Delete a certificate",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}
