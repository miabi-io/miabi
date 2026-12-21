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
	"testing"

	"github.com/miabi-io/miabi/internal/config"
)

func TestNormalizeMarketplaceURL(t *testing.T) {
	for in, want := range map[string]string{
		"":                                    "",
		config.OfficialMarketplaceURL + "/":   "",
		"https://templates.example.com/":      "https://templates.example.com",
		"https://cdn.example.com/export.json": "https://cdn.example.com/export.json",
	} {
		got, err := normalizeMarketplaceURL(in)
		if err != nil || got != want {
			t.Errorf("normalizeMarketplaceURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"ftp://x", "https://user:pw@x.example", "not a url", "file:///etc/passwd"} {
		if _, err := normalizeMarketplaceURL(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}
