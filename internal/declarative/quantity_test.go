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
package declarative

import "testing"

func TestFormatBytesRoundTrips(t *testing.T) {
	for _, n := range []int64{0, 1, 1000, 1 << 10, 3 << 20, 1610612736, 1 << 30, 5 << 30, 2048 << 30} {
		s := FormatBytes(n)
		back, err := (&ResourceSpec{Memory: s}).MemoryBytes()
		if err != nil || back != n {
			t.Errorf("FormatBytes(%d) = %q, parses back to %d (%v)", n, s, back, err)
		}
	}
	if got := FormatBytes(512 << 20); got != "512Mi" {
		t.Errorf("got %q", got)
	}
}

func TestFormatCPURoundTrips(t *testing.T) {
	for _, nc := range []int64{0, 250_000_000, 500_000_000, 1_000_000_000, 1_500_000_000, 16_000_000_000} {
		s := FormatCPU(nc)
		back, err := (&ResourceSpec{CPU: s}).NanoCPUs()
		if err != nil || back != nc {
			t.Errorf("FormatCPU(%d) = %q, parses back to %d (%v)", nc, s, back, err)
		}
	}
}

func TestPlanShowsQuantitiesAndSeesNoDriftAcrossSpellings(t *testing.T) {
	mk := func(size, mem, cpu string) *ResourceSet {
		set := NewResourceSet()
		set.Add(Resource{APIVersion: APIVersion, Kind: KindVolume, Metadata: Meta{Name: "data"}, Volume: &VolumeSpec{Size: size}})
		set.Add(Resource{APIVersion: APIVersion, Kind: KindApplication, Metadata: Meta{Name: "web"}, Application: &ApplicationSpec{Image: "nginx", Resources: &ResourceSpec{Memory: mem, CPU: cpu}}})
		return set
	}
	if p := BuildPlan(mk("1Gi", "512Mi", "0.5"), mk("1073741824", "536870912", "0.50"), PlanOptions{}); p.HasChanges() {
		t.Fatalf("same quantities spelled differently read as drift: %+v", p.Changes)
	}
	p := BuildPlan(mk("2Gi", "1Gi", "1"), mk("1073741824", "536870912", "0.5"), PlanOptions{})
	got := map[string]string{}
	for _, c := range p.Changes {
		for _, f := range c.Fields {
			got[f.Field] = f.From + " → " + f.To
		}
	}
	for field, want := range map[string]string{"size": "1Gi → 2Gi", "resources.memory": "512Mi → 1Gi", "resources.cpu": "0.5 → 1"} {
		if got[field] != want {
			t.Errorf("%s: got %q, want %q (all: %v)", field, got[field], want, got)
		}
	}
}
