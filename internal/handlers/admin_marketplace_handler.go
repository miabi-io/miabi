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
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/config"
	"github.com/miabi-io/miabi/internal/enterprise"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/marketplace"
	marketremote "github.com/miabi-io/miabi/internal/services/marketplace/remote"
	"github.com/miabi-io/miabi/internal/services/settings"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

const marketplaceSyncTimeout = 60 * time.Second

type AdminMarketplaceHandler struct {
	svc      *marketplace.Service
	store    *marketremote.Store
	repo     *repositories.SettingRepository
	provider *settings.Provider
	ee       enterprise.EE
	audit    *audit.Logger
	enabled  bool
}

func NewAdminMarketplaceHandler(svc *marketplace.Service, store *marketremote.Store, repo *repositories.SettingRepository, provider *settings.Provider, ee enterprise.EE, auditLog *audit.Logger, enabled bool) *AdminMarketplaceHandler {
	return &AdminMarketplaceHandler{svc: svc, store: store, repo: repo, provider: provider, ee: ee, audit: auditLog, enabled: enabled}
}

type MarketplaceSettings struct {
	// Enabled is false when MIABI_MARKETPLACE_ENABLED=false turned the sync off.
	Enabled     bool   `json:"enabled"`
	URL         string `json:"url"`
	OfficialURL string `json:"official_url"`
	// Pinned means MIABI_MARKETPLACE_URL sets the URL, so the console shows it read-only.
	Pinned bool `json:"pinned"`
	// CanCustomize is whether the license allows a marketplace other than the official one.
	CanCustomize          bool       `json:"can_customize"`
	ActiveURL             string     `json:"active_url"`
	UsingOfficialFallback bool       `json:"using_official_fallback"`
	Templates             int        `json:"templates"`
	SyncedAt              *time.Time `json:"synced_at,omitempty"`
	GeneratedAt           string     `json:"generated_at,omitempty"`
	LastError             string     `json:"last_error,omitempty"`
}

func (h *AdminMarketplaceHandler) view() MarketplaceSettings {
	v := MarketplaceSettings{
		Enabled:      h.enabled,
		URL:          strings.TrimSpace(h.provider.String(settings.KeyMarketplaceURL, "")),
		OfficialURL:  config.OfficialMarketplaceURL,
		Pinned:       h.provider.Pinned(settings.KeyMarketplaceURL),
		CanCustomize: h.ee != nil && h.ee.Mutable(enterprise.FlagPrivateRegistry),
	}
	if h.store != nil {
		v.ActiveURL, v.UsingOfficialFallback = h.store.Source()
		n, synced, generated := h.store.CatalogInfo()
		v.Templates, v.GeneratedAt, v.LastError = n, generated, h.store.LastError()
		if !synced.IsZero() {
			v.SyncedAt = &synced
		}
	}
	return v
}

func (h *AdminMarketplaceHandler) GetSettings(c *okapi.Context) error {
	return ok(c, h.view())
}

type UpdateMarketplaceSettingsRequest struct {
	Body struct {
		// URL is a marketplace server or a static export.json; empty means the official marketplace.
		URL string `json:"url" maxLength:"2048"`
	} `json:"body"`
}

func normalizeMarketplaceURL(raw string) (string, error) {
	v := strings.TrimRight(strings.TrimSpace(raw), "/")
	if v == "" || strings.EqualFold(v, config.OfficialMarketplaceURL) {
		return "", nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return "", errors.New("the marketplace URL must be an http(s) URL without credentials")
	}
	return v, nil
}

func (h *AdminMarketplaceHandler) UpdateSettings(c *okapi.Context, req *UpdateMarketplaceSettingsRequest) error {
	if !h.enabled {
		return c.AbortWithError(http.StatusConflict, errors.New("the marketplace is turned off by MIABI_MARKETPLACE_ENABLED=false"))
	}
	if h.provider.Pinned(settings.KeyMarketplaceURL) {
		return c.AbortWithError(http.StatusConflict, errors.New("MIABI_MARKETPLACE_URL sets the marketplace URL; change it there"))
	}
	next, err := normalizeMarketplaceURL(req.Body.URL)
	if err != nil {
		return c.AbortBadRequest(err.Error(), err)
	}
	if next != "" && !(h.ee != nil && h.ee.Mutable(enterprise.FlagPrivateRegistry)) {
		return c.AbortWithError(http.StatusPaymentRequired, enterprise.ErrLicenseRequired)
	}
	if err := h.repo.BulkUpsert([]models.Setting{{Key: settings.KeyMarketplaceURL, Value: next, Type: models.SettingTypeString}}); err != nil {
		return c.AbortInternalServerError("failed to save the marketplace URL", err)
	}
	h.provider.Invalidate()
	effective := next
	if effective == "" {
		effective = config.OfficialMarketplaceURL
	}
	h.store.SetConfigured(effective)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), marketplaceSyncTimeout)
		defer cancel()
		_ = h.store.Sync(ctx)
	}()
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{ActorID: &actor, Action: "admin.marketplace.update", TargetType: "marketplace", IP: c.RealIP(),
		Metadata: map[string]any{"url": effective}})
	return ok(c, h.view())
}

func (h *AdminMarketplaceHandler) Sync(c *okapi.Context) error {
	if !h.enabled {
		return c.AbortWithError(http.StatusConflict, errors.New("the marketplace is turned off by MIABI_MARKETPLACE_ENABLED=false"))
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), marketplaceSyncTimeout)
	defer cancel()
	// A failed sync is reported in last_error rather than as an error, so the page can show it beside the old catalog.
	_ = h.store.Sync(ctx)
	return ok(c, h.view())
}

type MarketplaceInsightsRequest struct {
	Period string `query:"period" enum:"7d,30d,90d,12m" default:"30d" description:"Window for install, uninstall, upgrade and failure counts."`
}

func periodStart(p string) time.Time {
	now := time.Now().UTC()
	switch p {
	case "7d":
		return now.AddDate(0, 0, -7)
	case "90d":
		return now.AddDate(0, 0, -90)
	case "12m":
		return now.AddDate(-1, 0, 0)
	default:
		return now.AddDate(0, 0, -30)
	}
}

func (h *AdminMarketplaceHandler) Insights(c *okapi.Context, req *MarketplaceInsightsRequest) error {
	if err := h.ee.Require(enterprise.FlagBusinessFeatures); err != nil {
		return entitlementAbort(c, err)
	}
	out, err := h.svc.Insights(periodStart(req.Period))
	if err != nil {
		return c.AbortInternalServerError("failed to load marketplace insights", err)
	}
	return ok(c, out)
}

type MarketplaceTemplateInsightRequest struct {
	Name   string `path:"name" required:"true"`
	Period string `query:"period" enum:"7d,30d,90d,12m" default:"30d"`
}

func (h *AdminMarketplaceHandler) TemplateInsight(c *okapi.Context, req *MarketplaceTemplateInsightRequest) error {
	if err := h.ee.Require(enterprise.FlagBusinessFeatures); err != nil {
		return entitlementAbort(c, err)
	}
	out, err := h.svc.TemplateInsightDetail(req.Name, periodStart(req.Period))
	if errors.Is(err, marketplace.ErrTemplateNotFound) {
		return c.AbortNotFound("template not found", err)
	}
	if err != nil {
		return c.AbortInternalServerError("failed to load template insights", err)
	}
	return ok(c, out)
}

type MarketplaceTemplateEventsRequest struct {
	Name string `path:"name" required:"true"`
	Page int    `query:"page" default:"0"`
	Size int    `query:"size" default:"20"`
}

func (h *AdminMarketplaceHandler) TemplateEvents(c *okapi.Context, req *MarketplaceTemplateEventsRequest) error {
	if err := h.ee.Require(enterprise.FlagBusinessFeatures); err != nil {
		return entitlementAbort(c, err)
	}
	page, size, offset := normalizePageParams(req.Page, req.Size)
	rows, total, err := h.svc.TemplateEvents(req.Name, size, offset)
	if err != nil {
		return c.AbortInternalServerError("failed to list template events", err)
	}
	return paginated(c, rows, total, page, size)
}
