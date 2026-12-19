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

package listsort

import (
	"errors"
	"slices"
	"testing"
	"time"
)

type row struct {
	Name     string
	Deployed *time.Time
	Size     int64
}

func names(rows []row) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Name
	}
	return out
}

func TestApply(t *testing.T) {
	early, late := time.Now().Add(-time.Hour), time.Now()
	fields := Fields[row]{
		"name":             func(r row) any { return r.Name },
		"last_deployed_at": func(r row) any { return r.Deployed },
		"size":             func(r row) any { return r.Size },
	}
	base := []row{{"app-10", &early, 5}, {"App-2", nil, 1}, {"app-1", &late, 9}}
	cases := []struct {
		spec string
		want []string
	}{
		{"", []string{"app-10", "App-2", "app-1"}},
		{"name", []string{"app-1", "App-2", "app-10"}},
		{"-name", []string{"app-10", "App-2", "app-1"}},
		{"last_deployed_at", []string{"app-10", "app-1", "App-2"}},
		{"-last_deployed_at", []string{"app-1", "app-10", "App-2"}},
		{"-size", []string{"app-1", "app-10", "App-2"}},
	}
	for _, tc := range cases {
		rows := slices.Clone(base)
		if err := Apply(rows, tc.spec, fields); err != nil {
			t.Fatalf("%q: %v", tc.spec, err)
		}
		if got := names(rows); !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %v, want %v", tc.spec, got, tc.want)
		}
	}
	var unknown *UnknownFieldError
	if err := Apply(slices.Clone(base), "password", fields); !errors.As(err, &unknown) || len(unknown.Allowed) != 3 {
		t.Errorf("unknown field: got %v", err)
	}
}

func TestNatural(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		less bool
	}{
		{"app-2", "app-10", true},
		{"app-010", "app-9", false},
		{"Alpha", "beta", true},
		{"web", "web-api", true},
	} {
		if got := Natural(tc.a, tc.b) < 0; got != tc.less {
			t.Errorf("Natural(%q, %q) < 0 = %v, want %v", tc.a, tc.b, got, tc.less)
		}
	}
}
