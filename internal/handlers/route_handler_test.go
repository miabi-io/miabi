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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/services/route"
)

func TestRouteMapErrInputErrorsAreBadRequest(t *testing.T) {
	h := &RouteHandler{}
	for _, tc := range []struct {
		err  error
		want int
	}{
		{route.ErrHostRequired, http.StatusBadRequest},
		{fmt.Errorf("%w: %q — %s", route.ErrAdvancedReservedKey, "hosts", "set it on the route"), http.StatusBadRequest},
		{fmt.Errorf("%w: %v", route.ErrAdvancedUnknownKey, errors.New("field foo not found")), http.StatusBadRequest},
		{errors.New("database is down"), http.StatusInternalServerError},
	} {
		app := okapi.New()
		app.Get("/r", func(c *okapi.Context) error { return h.mapErr(c, tc.err) })
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/r", nil))
		if rec.Code != tc.want {
			t.Errorf("%v: status %d, want %d", tc.err, rec.Code, tc.want)
		}
	}
}
