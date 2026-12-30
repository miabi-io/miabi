// Copyright (c) 2026 Jonas Kaninda.
//
// This file is part of Miabi.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// SPDX-License-Identifier: Apache-2.0

package stack

import (
	"slices"
	"testing"
)

func TestParseReadiness(t *testing.T) {
	for _, c := range []struct {
		name, out string
		want      []string
		fails     bool
	}{
		{"ready", `{"status":"ready","database":"ok","redis":"ok","docker":"ok"}`, nil, false},
		{"docker denied", "HTTP/1.0 503 Service Unavailable\r\nContent-Length: 80\r\n\r\n" +
			`{"status":"not ready","database":"ok","redis":"ok","docker":"permission denied"}`, []string{"docker: permission denied"}, false},
		{"no answer", "nc: bad address 'miabi'", nil, true},
	} {
		got, err := parseReadiness(c.out)
		if !slices.Equal(got, c.want) || (err != nil) != c.fails {
			t.Errorf("%s: got %v, %v", c.name, got, err)
		}
	}
}

func TestSameImage(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"docker.io/miabi/miabi:1.10.40", "miabi/miabi:1.10.40", true},
		{"docker.io/library/postgres:17-alpine", "postgres:17-alpine", true},
		{"miabi/miabi:1.10.40", "miabi/miabi:1.10.39", false},
		{"ghcr.io/miabi/miabi:1", "miabi/miabi:1", false},
		{"registry.example.com/library/postgres:17", "postgres:17", false},
	} {
		if got := SameImage(c.a, c.b); got != c.want {
			t.Errorf("SameImage(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
