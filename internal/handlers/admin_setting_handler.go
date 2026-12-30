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
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/analytics"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/registration"
	"github.com/miabi-io/miabi/internal/services/settings"
	"github.com/miabi-io/miabi/internal/storage"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

const reservedSettingPrefix = "app."

// "billing." holds the console connection (secrets included); only the admin Billing page writes it.
var reservedSettingPrefixes = []string{reservedSettingPrefix, "image.", "brand.", "billing.", "license."}

// maintenance_mode is retired: windows on the Maintenance page replaced it, and a written value would do nothing.
var reservedSettingKeys = map[string]bool{
	"cluster_name":             true,
	"maintenance_mode":         true,
	settings.KeyMarketplaceURL: true,
}

func isReservedSetting(key string) bool {
	if reservedSettingKeys[key] {
		return true
	}
	for _, p := range reservedSettingPrefixes {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}

var readOnlySettingKeys = map[string]bool{
	storage.InstallIDKey: true,
}

// AdminSettingHandler exposes platform-wide settings (super-admin only).
type AdminSettingHandler struct {
	repo          *repositories.SettingRepository
	provider      *settings.Provider
	audit         *audit.Logger
	reg           *registration.Service
	passwordReset bool
	analytics     *repositories.AnalyticsRepository
	geoip         *analytics.GeoIPSource
}

func NewAdminSettingHandler(repo *repositories.SettingRepository, provider *settings.Provider, auditLog *audit.Logger) *AdminSettingHandler {
	return &AdminSettingHandler{repo: repo, provider: provider, audit: auditLog}
}

// SetAuthAccess wires the env-fixed auth controls that AuthAccess reports.
func (h *AdminSettingHandler) SetAuthAccess(reg *registration.Service, passwordReset bool) {
	h.reg, h.passwordReset = reg, passwordReset
}

func (h *AdminSettingHandler) SetGeoIP(repo *repositories.AnalyticsRepository, src *analytics.GeoIPSource) {
	h.analytics, h.geoip = repo, src
}

const geoIPDataWindow = 30 * 24 * time.Hour

type GeoIPStatus struct {
	// CountryData reports whether any workspace recorded countries in the last 30 days.
	CountryData bool                     `json:"country_data"`
	Database    *analytics.GeoIPDatabase `json:"database,omitempty"`
	Credit      string                   `json:"credit" enum:"required,not_required,unknown"`
	Suggested   *analytics.GeoIPCredit   `json:"suggested,omitempty"`
}

func (h *AdminSettingHandler) GeoIP(c *okapi.Context) error {
	st := GeoIPStatus{Credit: analytics.GeoIPCreditUnknown}
	if h.analytics != nil {
		found, err := h.analytics.HasCountries(time.Now().UTC().Add(-geoIPDataWindow))
		if err != nil {
			return c.AbortInternalServerError("failed to read analytics", err)
		}
		st.CountryData = found
	}
	if st.Database = h.geoip.Database(c.Request().Context()); st.Database != nil {
		st.Credit, st.Suggested = analytics.GeoIPCreditFor(st.Database.Type)
	}
	return ok(c, st)
}

type AuthAccessStatus struct {
	RegistrationEnabled  bool   `json:"registration_enabled"`
	PasswordResetEnabled bool   `json:"password_reset_enabled"`
	Blocked              string `json:"blocked,omitempty"`
}

// AuthAccess reports the env-fixed registration and password-reset controls.
func (h *AdminSettingHandler) AuthAccess(c *okapi.Context) error {
	st := AuthAccessStatus{PasswordResetEnabled: h.passwordReset}
	if h.reg != nil {
		st.RegistrationEnabled = h.reg.Enabled()
		if err := h.reg.Available(); err != nil && st.RegistrationEnabled {
			st.Blocked = err.Error()
		}
	}
	return ok(c, st)
}

type UpdateSettingsRequest struct {
	Body UpdateSettingsRequestBody `json:"body"`
}

type UpdateSettingsRequestBody struct {
	Settings []struct {
		Key   string `json:"key" required:"true"`
		Value string `json:"value"`
		Type  string `json:"type" enum:"string,int,bool,json"`
	} `json:"settings" required:"true"`
}

// List returns all non-reserved settings.
func (h *AdminSettingHandler) List(c *okapi.Context) error {
	all, err := h.repo.All()
	if err != nil {
		return c.AbortInternalServerError("failed to list settings", err)
	}
	out := make([]models.Setting, 0, len(all))
	for _, s := range all {
		if isReservedSetting(s.Key) {
			continue
		}
		s.Pinned = h.provider != nil && h.provider.Pinned(s.Key)
		out = append(out, s)
	}
	return ok(c, out)
}

// savedKeys lets the audit trail say which setting changed, not only how many.
func savedKeys(rows []models.Setting) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Key)
	}
	return out
}

const (
	maxGeoIPOriginLength = 200
	maxGeoIPURLLength    = 2048
)

// Every workspace member sees the link, so a javascript: or relative URL must never be stored.
func validateGeoIPSetting(key, value string) error {
	switch key {
	case settings.KeyGeoIPOrigin:
		if utf8.RuneCountInString(value) > maxGeoIPOriginLength {
			return fmt.Errorf("geoip_origin must be at most %d characters", maxGeoIPOriginLength)
		}
	case settings.KeyGeoIPURL:
		if value == "" {
			return nil
		}
		u, err := url.Parse(value)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || len(value) > maxGeoIPURLLength {
			return errors.New("geoip_url must be an http(s) URL without credentials")
		}
	}
	return nil
}

func (h *AdminSettingHandler) Update(c *okapi.Context, req *UpdateSettingsRequest) error {
	if len(req.Body.Settings) == 0 {
		return c.AbortBadRequest("no settings supplied")
	}
	toSave := make([]models.Setting, 0, len(req.Body.Settings))
	for _, s := range req.Body.Settings {
		key := strings.TrimSpace(s.Key)
		if key == "" || isReservedSetting(key) {
			return c.AbortBadRequest("invalid or reserved setting key")
		}

		if readOnlySettingKeys[key] {
			continue
		}

		if h.provider != nil && h.provider.Pinned(key) {
			continue
		}
		t := models.SettingType(s.Type)
		if t == "" {
			t = models.SettingTypeString
		}
		// Provider.Int falls back to the default on a bad parse, so a typo would silently re-impose it.
		if t == models.SettingTypeInt && strings.TrimSpace(s.Value) != "" {
			if _, err := strconv.Atoi(strings.TrimSpace(s.Value)); err != nil {
				return c.AbortBadRequest(fmt.Sprintf("%s must be a whole number", key))
			}
		}
		if key == settings.KeyWorkspaceCreation && strings.TrimSpace(s.Value) == models.WorkspaceCreationConsole {
			return c.AbortBadRequest(`workspace_creation "console" is set only with MIABI_WORKSPACE_CREATION=console`)
		}
		if key == settings.KeyWorkspaceCreation && !models.ValidWorkspaceCreation(strings.TrimSpace(s.Value)) {
			return c.AbortBadRequest(`workspace_creation must be "anyone", "except_invited" or "admins_only"`)
		}
		if err := validateGeoIPSetting(key, strings.TrimSpace(s.Value)); err != nil {
			return c.AbortBadRequest(err.Error())
		}
		toSave = append(toSave, models.Setting{Key: key, Value: strings.TrimSpace(s.Value), Type: t})
	}
	if err := h.repo.BulkUpsert(toSave); err != nil {
		return c.AbortInternalServerError("failed to save settings", err)
	}
	h.provider.Invalidate()

	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{
		ActorID: &actor, Action: "admin.settings.update", TargetType: "settings",
		IP: c.RealIP(), Metadata: map[string]any{"count": len(toSave), "keys": savedKeys(toSave)},
	})
	return h.List(c)
}
