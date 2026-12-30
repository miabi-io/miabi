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
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/settings"
)

func TestValidateGeoIPSetting(t *testing.T) {
	cases := []struct {
		key, value string
		ok         bool
	}{
		{settings.KeyGeoIPURL, "", true},
		{settings.KeyGeoIPURL, "https://db-ip.com", true},
		{settings.KeyGeoIPURL, "http://geo.internal/about", true},
		{settings.KeyGeoIPURL, "javascript:alert(1)", false},
		{settings.KeyGeoIPURL, "//evil.example", false},
		{settings.KeyGeoIPURL, "db-ip.com", false},
		{settings.KeyGeoIPURL, "https://", false},
		{settings.KeyGeoIPURL, "https://user:pass@db-ip.com", false},
		{settings.KeyGeoIPURL, "https://db-ip.com/" + strings.Repeat("a", maxGeoIPURLLength), false},
		{settings.KeyGeoIPOrigin, "IP Geolocation by DB-IP", true},
		{settings.KeyGeoIPOrigin, strings.Repeat("é", maxGeoIPOriginLength), true},
		{settings.KeyGeoIPOrigin, strings.Repeat("é", maxGeoIPOriginLength+1), false},
		{"allowed_signup_domains", "not a url", true},
	}
	for _, c := range cases {
		if err := validateGeoIPSetting(c.key, c.value); (err == nil) != c.ok {
			t.Errorf("validateGeoIPSetting(%s, %.40q) = %v, want ok=%v", c.key, c.value, err, c.ok)
		}
	}
}

func TestGeoIPCredit(t *testing.T) {
	const link = "https://db-ip.com"
	cases := []struct{ name, origin, url, wantOrigin string }{
		{"unset", "", "", ""},
		{"origin only", "DB-IP", "", "DB-IP"},
		{"both", "DB-IP", link, "DB-IP"},
		{"url only", "", link, link},
	}
	for _, c := range cases {
		h := &AnalyticsHandler{settings: settings.NewFixedProvider(map[string]models.Setting{
			settings.KeyGeoIPOrigin: {Value: c.origin},
			settings.KeyGeoIPURL:    {Value: c.url},
		})}
		got := h.geoIPCredit()
		if c.wantOrigin == "" {
			if got != nil {
				t.Errorf("%s: got %+v, want no credit", c.name, got)
			}
			continue
		}
		if got == nil || got.Origin != c.wantOrigin || got.URL != c.url {
			t.Errorf("%s: got %+v", c.name, got)
		}
	}
}
