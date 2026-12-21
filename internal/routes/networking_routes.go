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
	"github.com/miabi-io/miabi/internal/dnscatalog"
	"github.com/miabi-io/miabi/internal/dto"
	"github.com/miabi-io/miabi/internal/handlers"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/analytics"
	"github.com/miabi-io/miabi/internal/services/network"
	"github.com/miabi-io/miabi/internal/services/portbinding"
	"github.com/miabi-io/miabi/internal/services/route"
)

func (r *Router) networkRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Networks", Description: "Managed Docker networks."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/networks"
	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.network.List,
			Summary:     "List networks",
			Response:    &dto.Response[[]network.Summary]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.network.Create),
			Summary:       "Create a network",
			Request:       &handlers.CreateNetworkRequest{},
			Response:      &dto.Response[models.Network]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{networkID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.network.Get,
			Summary:     "Get a network with its live addressing (IPv4, IPv6, gateways)",
			Response:    &dto.Response[network.Detail]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{networkID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.network.Delete,
			Summary:     "Delete a network",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}

func (r *Router) routeRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Routes", Description: "Goma Gateway routes."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/routes"
	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.route.List),
			Summary:     "List routes",
			Request:     &handlers.RouteListRequest{},
			Response:    &dto.Response[[]models.Route]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.route.Create),
			Summary:       "Create a route",
			Request:       &handlers.CreateRouteRequest{},
			Response:      &dto.Response[models.Route]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{routeID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.route.Get,
			Summary:     "Get a route",
			Response:    &dto.Response[models.Route]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{routeID}/flow",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.route.Flow,
			Summary:     "Get a route's request flow",
			Description: "The route as a request travels it: hosts and their domains, TLS, the serving gateway, the middleware chain with the statuses each can answer early, other routes on the same hosts, and the stable and canary backends with their releases and replica health.",
			Response:    &dto.Response[route.Flow]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{routeID}/flow/stats",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.route.Stats),
			Summary:     "Get a route's recent traffic",
			Description: "Requests, visitors, status classes, exact 3xx–5xx codes, p95 and mean latency, mean time spent in the gateway, and a per-minute series for one route over `range` (default 15m, at most 24h), ending at the last complete minute. `enabled` is false when Workspace Analytics is off.",
			Request:     &handlers.RouteStatsRequest{},
			Response:    &dto.Response[analytics.RouteStats]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{routeID}/flow/trace",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.route.Trace),
			Summary:     "Trace a request through a route",
			Description: "Follows one imagined request through the route's configuration and says where it ends: a redirect, an early answer from a middleware, a longer route on the same host, maintenance, or the stable or canary release. Nothing is sent to the app, and the request (headers included) is never logged or stored. Runtime decisions such as rate limits and token validity are reported as notes, not results.",
			Request:     &handlers.TraceRouteRequest{},
			Response:    &dto.Response[route.Trace]{},
		},
		{
			Method:      http.MethodPatch,
			Path:        base + "/{routeID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.route.Update),
			Summary:     "Update a route",
			Request:     &handlers.UpdateRouteRequest{},
			Response:    &dto.Response[models.Route]{},
		},
		{
			Method:      http.MethodPatch,
			Path:        base + "/{routeID}/enabled",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.route.SetEnabled),
			Summary:     "Enable or disable a route",
			Request:     &handlers.SetRouteEnabledRequest{},
			Response:    &dto.Response[models.Route]{},
		},
		{
			Method:      http.MethodPatch,
			Path:        base + "/{routeID}/security",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.route.SetSecurity),
			Summary:     "Set a route's gateway security switches",
			Request:     &handlers.SetRouteSecurityRequest{},
			Response:    &dto.Response[models.Route]{},
		},
		{
			Method:      http.MethodPatch,
			Path:        base + "/{routeID}/maintenance",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.route.SetMaintenance),
			Summary:     "Put a route into or out of maintenance mode",
			Request:     &handlers.SetRouteMaintenanceRequest{},
			Response:    &dto.Response[models.Route]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{routeID}/middlewares",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.route.AttachMiddleware),
			Summary:     "Attach a middleware to a route",
			Request:     &handlers.AttachRouteMiddlewareRequest{},
			Response:    &dto.Response[models.Route]{},
		},
		{
			Method:      http.MethodPut,
			Path:        base + "/{routeID}/middlewares",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.route.SetMiddlewares),
			Summary:     "Replace a route's middleware chain, in execution order",
			Request:     &handlers.SetRouteMiddlewaresRequest{},
			Response:    &dto.Response[models.Route]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{routeID}/middlewares/{name}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.route.DetachMiddleware,
			Summary:     "Detach a middleware from a route",
			Response:    &dto.Response[models.Route]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{routeID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.route.Delete,
			Summary:     "Delete a route",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}

func (r *Router) domainRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Domains", Description: "Owned domains: DNS-verified hostnames with a default TLS policy."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/domains"
	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.domain.List),
			Summary:     "List domains",
			Request:     &handlers.ListDomainsRequest{},
			Response:    &dto.Response[[]handlers.DomainView]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.domain.Create),
			Summary:       "Register a domain",
			Request:       &handlers.CreateDomainRequest{},
			Response:      &dto.Response[handlers.DomainView]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{domainID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.domain.Get,
			Summary:     "Get a domain",
			Response:    &dto.Response[handlers.DomainDetail]{},
		},
		{
			Method:      http.MethodPatch,
			Path:        base + "/{domainID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.domain.Update),
			Summary:     "Update a domain",
			Request:     &handlers.UpdateDomainRequest{},
			Response:    &dto.Response[handlers.DomainView]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{domainID}/verify",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.domain.Verify,
			Summary:     "Verify domain ownership via DNS",
			Response:    &dto.Response[handlers.DomainView]{},
		},
		{
			Method:      http.MethodPut,
			Path:        base + "/{domainID}/dns-provider",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     okapi.H(r.h.domain.SetDNSProvider),
			Summary:     "Link or unlink a DNS provider for automated DNS",
			Request:     &handlers.SetDNSProviderRequest{},
			Response:    &dto.Response[handlers.DomainView]{},
		},
		{
			Method:      http.MethodPut,
			Path:        base + "/{domainID}/certificate",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.domain.SetCertificate),
			Summary:     "Attach or detach the certificate served by routes under the domain",
			Request:     &handlers.SetDomainCertificateRequest{},
			Response:    &dto.Response[handlers.DomainView]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{domainID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.domain.Delete,
			Summary:     "Delete a domain",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}

// dnsProviderRoutes registers workspace DNS provider connections; credentials are write-only.
func (r *Router) dnsProviderRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "DNS Providers", Description: "Connected DNS hosts for automated ownership verification and app records."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/dns/providers"
	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/dns-provider-catalog",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.dnsProvider.Catalog,
			Summary:     "List connectable DNS hosts and their credential fields",
			Response:    &dto.Response[[]dnscatalog.Descriptor]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.dnsProvider.List,
			Summary:     "List DNS providers",
			Response:    &dto.Response[[]handlers.DNSProviderView]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleAdmin),
			Handler:       okapi.H(r.h.dnsProvider.Connect),
			Summary:       "Connect a DNS provider",
			Request:       &handlers.ConnectDNSProviderRequest{},
			Response:      &dto.Response[handlers.DNSProviderView]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{providerID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.dnsProvider.Get,
			Summary:     "Get a DNS provider",
			Response:    &dto.Response[models.DNSProvider]{},
		},
		{
			Method:      http.MethodPut,
			Path:        base + "/{providerID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     okapi.H(r.h.dnsProvider.Update),
			Summary:     "Rotate a DNS provider's credentials",
			Request:     &handlers.UpdateDNSProviderRequest{},
			Response:    &dto.Response[handlers.DNSProviderView]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{providerID}/test",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     okapi.H(r.h.dnsProvider.Test),
			Summary:     "Test a DNS provider connection against a zone",
			Request:     &handlers.TestDNSProviderRequest{},
			Response:    &dto.Response[models.DNSProvider]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{providerID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.dnsProvider.Delete,
			Summary:     "Disconnect a DNS provider",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}

// portBindingRoutes registers host port binding requests plus the platform-admin review endpoints.
func (r *Router) portBindingRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Port Bindings", Description: "Host port bindings (admin-validated)."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	admin := []okapi.Middleware{r.authenticate, r.systemAdmin}
	const base = "/{workspace}/port-bindings"

	sys := r.v1.Group("/system").WithTagInfo(okapi.GroupTag{Name: "Port Bindings", Description: "Host port bindings (admin-validated)."})

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.portBinding.List),
			Summary:     "List port bindings",
			Request:     &handlers.PortBindingListRequest{},
			Response:    &dto.Response[[]models.PortBinding]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/suggest",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.portBinding.Suggest),
			Summary:     "Suggest a free host port on the app's node",
			Request:     &handlers.PortBindingSuggestRequest{},
			Response:    &dto.Response[handlers.PortBindingSuggestion]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.portBinding.Request),
			Summary:       "Request a host port binding",
			Request:       &handlers.RequestPortBindingRequest{},
			Response:      &dto.Response[models.PortBinding]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{bindingID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.portBinding.Cancel,
			Summary:     "Cancel a port binding",
			Response:    &dto.Response[dto.MessageData]{},
		},

		{
			Method:      http.MethodGet,
			Path:        "/port-bindings",
			Group:       sys,
			Middlewares: admin,
			Handler:     okapi.H(r.h.portBinding.AdminList),
			Summary:     "List port bindings for review (admin)",
			Request:     &handlers.PortBindingAdminListRequest{},
			Response:    &dto.Response[[]models.PortBinding]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/ports",
			Group:       sys,
			Middlewares: admin,
			Handler:     r.h.portBinding.AdminOverview,
			Summary:     "Every external port per node, reconciled against the nodes (admin)",
			Response:    &dto.Response[portbinding.Overview]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/port-bindings/{bindingID}/approve",
			Group:       sys,
			Middlewares: admin,
			Handler:     okapi.H(r.h.portBinding.Approve),
			Summary:     "Approve a port binding (admin)",
			Request:     &handlers.ReviewPortBindingRequest{},
			Response:    &dto.Response[models.PortBinding]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/port-bindings/{bindingID}/reject",
			Group:       sys,
			Middlewares: admin,
			Handler:     okapi.H(r.h.portBinding.Reject),
			Summary:     "Reject a port binding (admin)",
			Request:     &handlers.ReviewPortBindingRequest{},
			Response:    &dto.Response[models.PortBinding]{},
		},
	}
}

func (r *Router) middlewareRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Middlewares", Description: "Goma Gateway middlewares."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/middlewares"
	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/middleware-catalog",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.middleware.Catalog,
			Summary:     "List the curated middleware-type catalog (security policies)",
			Response:    &dto.Response[handlers.MiddlewareCatalog]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.middleware.List,
			Summary:     "List middlewares",
			Response:    &dto.Response[[]models.Middleware]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.middleware.Create),
			Summary:       "Create a middleware",
			Request:       &handlers.CreateMiddlewareRequest{},
			Response:      &dto.Response[models.Middleware]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{middlewareID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.middleware.Get,
			Summary:     "Get a middleware",
			Response:    &dto.Response[models.Middleware]{},
		},
		{
			Method:      http.MethodPatch,
			Path:        base + "/{middlewareID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.middleware.Update),
			Summary:     "Update a middleware",
			Request:     &handlers.UpdateMiddlewareRequest{},
			Response:    &dto.Response[models.Middleware]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{middlewareID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.middleware.Delete,
			Summary:     "Delete a middleware",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}
