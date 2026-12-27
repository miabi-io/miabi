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
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/dto"
	"github.com/miabi-io/miabi/internal/handlers"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/analytics"
	"github.com/miabi-io/miabi/internal/services/marketplace"
	"github.com/miabi-io/miabi/internal/services/monitoring"
)

func (r *Router) monitoringRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Monitoring", Description: "Workspace overview and application metrics."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/overview",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.monitoring.Overview),
			Summary:     "Workspace health & resource overview",
			Request:     &handlers.OverviewRequest{},
			Response:    &dto.Response[monitoring.Overview]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/usage/live",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.monitoring.WorkspaceUsageLive,
			Summary:     "Live workspace resource usage (aggregated container stats, snapshot)",
			Response:    &dto.Response[monitoring.WorkspaceSample]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/usage/live/stream",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.monitoring.WorkspaceUsageStream),
			Summary:     "Live workspace resource usage (SSE)",
			Request:     &handlers.MonitoringUsageStreamRequest{},
			Options:     []okapi.RouteOption{okapi.DocResponseDescription(200, "Server-sent events stream: one aggregated workspace usage sample per interval")},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/usage/history",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.monitoring.WorkspaceUsageHistory),
			Summary:     "Workspace resource usage history (aggregated scraper samples)",
			Request:     &handlers.MonitoringUsageHistoryRequest{},
			Response:    &dto.Response[[]monitoring.WorkspaceHistoryPoint]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/apps/{appID}/metrics",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.monitoring.AppMetrics,
			Summary:     "App resource metrics (snapshot)",
			Options:     []okapi.RouteOption{okapi.DocQueryParam("replica", "integer", "Replica id; by default all the app's running containers added up", false)},
			Response:    &dto.Response[docker.StatsSample]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/apps/{appID}/metrics/stream",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.monitoring.AppMetricsStream,
			Summary:     "App resource metrics (SSE)",
			Options:     []okapi.RouteOption{okapi.DocResponseDescription(200, "Server-sent events stream: one usage sample per tick"), okapi.DocQueryParam("replica", "integer", "Replica id; by default all the app's running containers added up", false)},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/apps/{appID}/metrics/history",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.monitoring.AppMetricsHistory),
			Summary:     "App resource metrics history",
			Request:     &handlers.MonitoringAppHistoryRequest{},
			Response:    &dto.Response[[]models.MetricSample]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/analytics",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.analytics.Report),
			Summary:     "Workspace analytics (HTTP traffic, performance, web)",
			Request:     &handlers.AnalyticsQueryRequest{},
			Response:    &dto.Response[analytics.Report]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/analytics/apps",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.analytics.Apps),
			Summary:     "Applications with analytics data in the window (for the app filter)",
			Request:     &handlers.AnalyticsAppsRequest{},
			Response:    &dto.Response[handlers.AnalyticsAppIDs]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/analytics/summary",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.analytics.Summary),
			Summary:     "Headline traffic totals + request series for the dashboard",
			Request:     &handlers.AnalyticsQueryRequest{},
			Response:    &dto.Response[analytics.Summary]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/analytics/live",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.analytics.Live),
			Summary:     "Visitors active in the last few minutes",
			Request:     &handlers.AnalyticsLiveRequest{},
			Response:    &dto.Response[handlers.AnalyticsLiveVisitors]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/analytics/export",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.analytics.Export),
			Summary:     "Export analytics time series as CSV (Enterprise)",
			Request:     &handlers.AnalyticsQueryRequest{},
			Options:     []okapi.RouteOption{okapi.DocResponseDescription(200, "CSV file download (text/csv): one row per time bucket")},
		},
	}
}

func (r *Router) marketplaceRoutes() []okapi.RouteDefinition {
	cat := r.v1.Group("/marketplace").WithTagInfo(okapi.GroupTag{Name: "Marketplace", Description: "One-click application & database templates."})
	ws := r.v1.Group("/workspaces")
	scopedDev := []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(models.WorkspaceRoleDeveloper)}
	scopedViewer := []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(models.WorkspaceRoleViewer)}
	scopedAdmin := []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(models.WorkspaceRoleAdmin)}

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        "/templates",
			Group:       cat,
			Middlewares: []okapi.Middleware{r.authenticate},
			Handler:     r.h.marketplace.ListTemplates,
			Summary:     "List marketplace templates",
			Response:    &dto.Response[[]marketplace.CatalogEntry]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/templates/{name}",
			Group:       cat,
			Middlewares: []okapi.Middleware{r.authenticate},
			Handler:     okapi.H(r.h.marketplace.GetTemplate),
			Summary:     "Get a template",
			Request:     &handlers.MarketplaceTemplateVersionRequest{},
			Response:    &dto.Response[handlers.MarketplaceTemplateDetail]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/marketplace/templates",
			Group:       ws,
			Middlewares: scopedViewer,
			Handler:     r.h.marketplace.ListWorkspaceTemplates,
			Summary:     "List templates (official + custom)",
			Response:    &dto.Response[[]marketplace.CatalogEntry]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/marketplace/templates/{name}",
			Group:       ws,
			Middlewares: scopedViewer,
			Handler:     okapi.H(r.h.marketplace.GetWorkspaceTemplate),
			Summary:     "Get a template (workspace-scoped)",
			Request:     &handlers.MarketplaceTemplateVersionRequest{},
			Response:    &dto.Response[handlers.MarketplaceTemplateDetail]{},
		},
		{
			Method:        http.MethodPost,
			Path:          "/{workspace}/marketplace/templates/import",
			Group:         ws,
			Middlewares:   scopedDev,
			Handler:       okapi.H(r.h.marketplace.ImportTemplate),
			Summary:       "Import a custom template",
			Request:       &handlers.ImportRequest{},
			Response:      &dto.Response[marketplace.CatalogEntry]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/marketplace/templates/{name}/raw",
			Group:       ws,
			Middlewares: scopedDev,
			Handler:     okapi.H(r.h.marketplace.GetCustomTemplateYAML),
			Summary:     "Get a custom template's manifest YAML",
			Request:     &handlers.MarketplaceTemplateVersionRequest{},
			Response:    &dto.Response[handlers.MarketplaceTemplateYAML]{},
		},
		{
			Method:      http.MethodPut,
			Path:        "/{workspace}/marketplace/templates/{name}",
			Group:       ws,
			Middlewares: scopedDev,
			Handler:     okapi.H(r.h.marketplace.UpdateTemplate),
			Summary:     "Update a custom template",
			Request:     &handlers.UpdateTemplateRequest{},
			Response:    &dto.Response[marketplace.CatalogEntry]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        "/{workspace}/marketplace/templates/{name}",
			Group:       ws,
			Middlewares: scopedDev,
			Handler:     r.h.marketplace.DeleteTemplate,
			Summary:     "Delete a custom template",
			Response:    &dto.Response[handlers.MarketplaceTemplateDeleted]{},
		},
		{
			Method:        http.MethodPost,
			Path:          "/{workspace}/marketplace/install",
			Group:         ws,
			Middlewares:   scopedDev,
			Handler:       okapi.H(r.h.marketplace.Install),
			Summary:       "Install a template",
			Request:       &handlers.InstallRequest{},
			Response:      &dto.Response[marketplace.InstallResult]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:        http.MethodPost,
			Path:          "/{workspace}/marketplace/install/jobs",
			Group:         ws,
			Middlewares:   scopedDev,
			Handler:       okapi.H(r.h.marketplace.StartInstall),
			Summary:       "Start an async install (live progress via SSE)",
			Request:       &handlers.InstallRequest{},
			Response:      &dto.Response[marketplace.InstallJob]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/marketplace/install/jobs/{jobID}",
			Group:       ws,
			Middlewares: scopedViewer,
			Handler:     r.h.marketplace.InstallJob,
			Summary:     "Get an install job snapshot",
			Response:    &dto.Response[marketplace.InstallJob]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/marketplace/install/jobs/{jobID}/events",
			Group:       ws,
			Middlewares: scopedViewer,
			Handler:     r.h.marketplace.InstallJobEvents,
			Summary:     "Stream install progress (SSE)",
			Options:     []okapi.RouteOption{okapi.DocResponseDescription(200, "Server-sent events stream: install job progress events until the job finishes")},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/marketplace/installs",
			Group:       ws,
			Middlewares: scopedViewer,
			Handler:     r.h.marketplace.ListInstalls,
			Summary:     "List template installs",
			Response:    &dto.Response[[]marketplace.InstallView]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/marketplace/databases",
			Group:       ws,
			Middlewares: scopedDev,
			Handler:     okapi.H(r.h.marketplace.LocationDatabases),
			Summary:     "List the database instances an install into a location may reuse",
			Request:     &handlers.MarketplaceLocationDatabasesRequest{},
			Response:    &dto.Response[[]models.DatabaseInstance]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/marketplace/installs/{installID}/upgrade/plan",
			Group:       ws,
			Middlewares: scopedDev,
			Handler:     okapi.H(r.h.marketplace.UpgradePlan),
			Summary:     "Preview an install upgrade (diff)",
			Request:     &handlers.MarketplaceTemplateVersionRequest{},
			Response:    &dto.Response[marketplace.UpgradePlan]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/{workspace}/marketplace/installs/{installID}/upgrade",
			Group:       ws,
			Middlewares: scopedDev,
			Handler:     okapi.H(r.h.marketplace.Upgrade),
			Summary:     "Upgrade an install to a newer version",
			Request:     &handlers.UpgradeRequest{},
			Response:    &dto.Response[marketplace.UpgradeApplyResult]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        "/{workspace}/marketplace/installs/{installID}",
			Group:       ws,
			Middlewares: scopedAdmin,
			Handler:     r.h.marketplace.Uninstall,
			Summary:     "Uninstall a template",
			Response:    &dto.Response[marketplace.UninstallResult]{},
		},
	}
}
