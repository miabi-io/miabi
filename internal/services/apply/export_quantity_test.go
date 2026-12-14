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
package apply

import (
	"testing"

	"github.com/miabi-io/miabi/internal/declarative"
	"github.com/miabi-io/miabi/internal/models"
)

func TestShortQuantity(t *testing.T) {
	for in, want := range map[string]string{
		"1073741824": "1Gi",
		"5368709120": "5Gi",
		"536870912":  "512Mi",
		"1610612736": "1536Mi",
		"2048":       "2Ki",
		"1000":       "1000",
		"0":          "0",
		"":           "",
		"5Gi":        "5Gi",
	} {
		got := shortQuantity(in)
		if got != want {
			t.Errorf("shortQuantity(%q) = %q, want %q", in, got, want)
		}
		before, _ := (&declarative.ResourceSpec{Memory: in}).MemoryBytes()
		after, _ := (&declarative.ResourceSpec{Memory: got}).MemoryBytes()
		if before != after {
			t.Errorf("%q → %q changes the size: %d → %d", in, got, before, after)
		}
	}
}

func TestExportWritesShortMemory(t *testing.T) {
	spec := appResource(&models.Application{Name: "web", Image: "nginx", MemoryBytes: 512 << 20, NanoCPUs: 500_000_000}, nil, nil, nil, nil, nil).Application
	trimDefaults(spec, "")
	if spec.Resources == nil || spec.Resources.Memory != "512Mi" || spec.Resources.CPU != "0.5" {
		t.Fatalf("resources = %+v", spec.Resources)
	}
}
