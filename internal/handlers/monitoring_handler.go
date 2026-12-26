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
	"time"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/services/monitoring"
)

type MonitoringHandler struct {
	svc *monitoring.Service
}

func NewMonitoringHandler(svc *monitoring.Service) *MonitoringHandler {
	return &MonitoringHandler{svc: svc}
}

type OverviewRequest struct {
	Live bool `query:"live" description:"Inspect each app so status, health and the running/failed counts reflect the engine, not the last deploy"`
}

// Overview returns a workspace health/resource summary.
func (h *MonitoringHandler) Overview(c *okapi.Context, req *OverviewRequest) error {
	ov, err := h.svc.WorkspaceOverview(c.Request().Context(), middlewares.WorkspaceID(c), req.Live)
	if err != nil {
		return c.AbortInternalServerError("failed to build overview", err)
	}
	return ok(c, ov)
}

// AppMetrics returns a single resource-usage sample for an app.
func (h *MonitoringHandler) AppMetrics(c *okapi.Context) error {
	appID, err := appIDParam(c)
	if err != nil {
		return c.AbortBadRequest("invalid app id")
	}
	sample, err := h.svc.AppMetrics(c.Request().Context(), middlewares.WorkspaceID(c), appID, replicaParam(c))
	if err != nil {
		// The app is running on an unmanaged node; claiming "no active container" would be false.
		if errors.Is(err, monitoring.ErrTaskOnUnmanagedNode) {
			return c.AbortWithError(409, err)
		}
		if errors.Is(err, monitoring.ErrNoActiveContainer) {
			return c.AbortWithError(409, err)
		}
		return c.AbortInternalServerError("failed to read metrics", err)
	}
	return ok(c, sample)
}

type MonitoringAppHistoryRequest struct {
	Since string `query:"since" default:"1h" description:"Look-back window as a Go duration (e.g. 15m, 6h); invalid or non-positive values give 1h"`
	Limit int    `query:"limit" default:"1000" description:"Samples to return, 1 to 5000; other values give 1000"`
}

func (h *MonitoringHandler) AppMetricsHistory(c *okapi.Context, req *MonitoringAppHistoryRequest) error {
	appID, err := appIDParam(c)
	if err != nil {
		return c.AbortBadRequest("invalid app id")
	}
	window := positiveDuration(req.Since, time.Hour)
	limit := req.Limit
	if limit <= 0 || limit > 5000 {
		limit = 1000
	}
	samples, err := h.svc.History(middlewares.WorkspaceID(c), appID, time.Now().Add(-window), limit)
	if err != nil {
		return c.AbortInternalServerError("failed to read metrics history", err)
	}
	return ok(c, samples)
}

func (h *MonitoringHandler) WorkspaceUsageLive(c *okapi.Context) error {
	sample, err := h.svc.WorkspaceLiveUsage(c.Request().Context(), middlewares.WorkspaceID(c))
	if err != nil {
		return c.AbortInternalServerError("failed to read live usage", err)
	}
	return ok(c, sample)
}

type MonitoringUsageStreamRequest struct {
	Interval string `query:"interval" default:"3s" description:"Sample interval as a Go duration, clamped to 1s..30s; invalid values give 3s"`
}

func (h *MonitoringHandler) WorkspaceUsageStream(c *okapi.Context, req *MonitoringUsageStreamRequest) error {
	interval := 3 * time.Second
	if d, err := time.ParseDuration(req.Interval); err == nil {
		interval = d
	}
	if interval < time.Second {
		interval = time.Second
	}
	if interval > 30*time.Second {
		interval = 30 * time.Second
	}
	return h.svc.StreamWorkspaceUsage(c.Request().Context(), middlewares.WorkspaceID(c), interval, func(s monitoring.WorkspaceSample) error {
		return c.SSESendJSON(s)
	})
}

type MonitoringUsageHistoryRequest struct {
	Since  string `query:"since" default:"1h" description:"Look-back window as a Go duration (e.g. 15m, 6h); invalid or non-positive values give 1h"`
	Bucket string `query:"bucket" default:"1m" description:"Aggregation bucket as a Go duration; invalid or non-positive values give 1m"`
}

func (h *MonitoringHandler) WorkspaceUsageHistory(c *okapi.Context, req *MonitoringUsageHistoryRequest) error {
	window := positiveDuration(req.Since, time.Hour)
	bucket := positiveDuration(req.Bucket, time.Minute)
	points, err := h.svc.WorkspaceUsageHistory(middlewares.WorkspaceID(c), time.Now().Add(-window), bucket)
	if err != nil {
		return c.AbortInternalServerError("failed to read usage history", err)
	}
	return ok(c, points)
}

// AppMetricsStream streams live resource-usage samples over SSE.
func (h *MonitoringHandler) AppMetricsStream(c *okapi.Context) error {
	appID, err := appIDParam(c)
	if err != nil {
		return c.AbortBadRequest("invalid app id")
	}
	err = h.svc.StreamAppMetrics(c.Request().Context(), middlewares.WorkspaceID(c), appID, replicaParam(c), func(s docker.StatsSample) error {
		return c.SSESendJSON(s)
	})
	if errors.Is(err, monitoring.ErrTaskOnUnmanagedNode) || errors.Is(err, monitoring.ErrNoActiveContainer) {
		return c.AbortWithError(409, err)
	}
	return err
}

func positiveDuration(raw string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		return d
	}
	return def
}
