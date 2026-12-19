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
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jkaninda/okapi"
)

func sortEnum(t *testing.T, req any) []string {
	t.Helper()
	f, ok := reflect.TypeOf(req).Elem().FieldByName("Sort")
	if !ok {
		t.Fatalf("%T has no Sort field", req)
	}
	return strings.Split(f.Tag.Get("enum"), ",")
}

func fieldsEnum[T any](fields map[string]func(T) any) []string {
	var out []string
	for name := range fields {
		out = append(out, name, "-"+name)
	}
	return out
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// Tags must be literals, so this keeps each enum in step with the fields the handler can sort by.
func TestSortEnumsMatchFields(t *testing.T) {
	cases := []struct {
		req  any
		want []string
	}{
		{&ListAppsRequest{}, fieldsEnum(appSortFields)},
		{&ListDatabasesRequest{}, fieldsEnum(databaseSortFields)},
		{&ListVolumesRequest{}, fieldsEnum(volumeSortFields)},
		{&ListJobsRequest{}, fieldsEnum(jobSortFields)},
		{&ListStacksRequest{}, fieldsEnum(stackSortFields)},
		{&ListDomainsRequest{}, fieldsEnum(domainSortFields)},
	}
	for _, tc := range cases {
		if got := sortEnum(t, tc.req); !sameSet(got, tc.want) {
			t.Errorf("%T enum = %v, want %v", tc.req, got, tc.want)
		}
	}
	var secrets []string
	for _, c := range secretSortColumns {
		secrets = append(secrets, c, "-"+c)
	}
	if got := sortEnum(t, &SecretListRequest{}); !sameSet(got, secrets) {
		t.Errorf("SecretListRequest enum = %v, want %v", got, secrets)
	}
}

func TestSortEnumRejectsUnknownField(t *testing.T) {
	app := okapi.New()
	app.Get("/volumes", okapi.H(func(c *okapi.Context, req *ListVolumesRequest) error {
		return c.OK(req.Sort)
	}))
	for _, tc := range []struct {
		query string
		code  int
	}{
		{"", http.StatusOK},
		{"?sort=-size", http.StatusOK},
		{"?sort=password", http.StatusBadRequest},
	} {
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/volumes"+tc.query, nil))
		if rec.Code != tc.code {
			t.Errorf("GET /volumes%s = %d, want %d (%s)", tc.query, rec.Code, tc.code, rec.Body)
		}
	}
}
