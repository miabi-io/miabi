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
	"encoding/json"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/application"
)

func TestAppListItemKeepsAppFieldsFlat(t *testing.T) {
	raw, err := json.Marshal(AppListItem{
		Application: models.Application{Name: "web", Image: "nginx"},
		Live:        &application.LiveSummary{Status: "running", Ready: 1, Desired: 1, RestartCount: 3},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	live, _ := got["live"].(map[string]any)
	if got["name"] != "web" || got["image"] != "nginx" || live == nil || live["restart_count"] != float64(3) {
		t.Fatalf("unexpected shape: %s", raw)
	}
}
