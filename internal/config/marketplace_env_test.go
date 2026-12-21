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

package config

import (
	"os"
	"testing"
)

func TestMarketplaceURLBlank(t *testing.T) {
	t.Setenv("MIABI_MARKETPLACE_URL", "x")
	os.Unsetenv("MIABI_MARKETPLACE_URL")
	if marketplaceURLBlank() {
		t.Fatal("unset URL must not read as the kill switch")
	}
	t.Setenv("MIABI_MARKETPLACE_URL", " ")
	if !marketplaceURLBlank() {
		t.Fatal("a set but empty URL is the offline kill switch")
	}
	t.Setenv("MIABI_MARKETPLACE_URL", "https://templates.example.com")
	if marketplaceURLBlank() {
		t.Fatal("a URL is not blank")
	}
}
