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

package middlewares

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/models"
)

func call(t *testing.T, required, authMethod, scopes string) (int, bool, http.Header, []ScopeViolation) {
	t.Helper()
	var seen []ScopeViolation
	reached := false

	app := okapi.New()
	seed := func(c *okapi.Context) error {
		if authMethod != "" {
			c.Set(CtxAuthMethod, authMethod)
			c.Set(CtxAPIKeyScopes, scopes)
			c.Set(CtxAPIKeyID, 7)
			c.Set(CtxUserID, 3)
		}
		return c.Next()
	}
	guard := RequireScope(required, func(v ScopeViolation) { seen = append(seen, v) })
	app.Get("/api/v1/thing", func(c *okapi.Context) error {
		reached = true
		return c.JSON(http.StatusOK, map[string]string{"ok": "1"})
	}, okapi.UseMiddleware(seed), okapi.UseMiddleware(guard))

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/thing", nil))
	return rec.Code, reached, rec.Header(), seen
}

func TestRequireScope_Refuses(t *testing.T) {
	code, reached, hdr, seen := call(t, models.ScopeWrite, "api_key", "read")
	if hdr.Get(ScopeViolationHeader) != models.ScopeWrite {
		t.Errorf("%s = %q, want %q", ScopeViolationHeader, hdr.Get(ScopeViolationHeader), models.ScopeWrite)
	}
	if code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", code)
	}
	if reached {
		t.Error("the handler ran despite the missing scope")
	}
	if len(seen) != 1 {
		t.Errorf("violations = %+v, want one", seen)
	}
}

// A key that satisfies the requirement through the ladder passes silently.
func TestRequireScope_LadderSatisfies(t *testing.T) {
	for _, tc := range []struct{ granted, required string }{
		{"admin", models.ScopeWrite},
		{"*", models.ScopeAdmin},
		{"write", models.ScopeRead},
		{"deploy", models.ScopeDeploy},
		{"read,write,deploy", models.ScopeDeploy},
	} {
		code, reached, _, seen := call(t, tc.required, "api_key", tc.granted)
		if code != http.StatusOK || !reached || len(seen) != 0 {
			t.Errorf("granted %q required %q: status %d reached %v violations %d", tc.granted, tc.required, code, reached, len(seen))
		}
	}
}

// The console holds no API key and must not start failing.
func TestRequireScope_IgnoresSessionCallers(t *testing.T) {
	code, reached, _, seen := call(t, models.ScopeAdmin, "jwt", "")
	if code != http.StatusOK || !reached || len(seen) != 0 {
		t.Errorf("a JWT caller was scope-checked: status %d reached %v violations %d", code, reached, len(seen))
	}
	code, reached, _, _ = call(t, models.ScopeAdmin, "", "")
	if code != http.StatusOK || !reached {
		t.Errorf("an unauthenticated route was scope-checked: status %d reached %v", code, reached)
	}
}

// An empty scope set is read-only: the CLI's read-only MCP default relies on it.
func TestRequireScope_EmptyScopeSetIsReadOnly(t *testing.T) {
	code, _, _, _ := call(t, models.ScopeWrite, "api_key", "")
	if code != http.StatusForbidden {
		t.Errorf("empty scope set on a write = %d, want 403", code)
	}
	code, _, _, _ = call(t, models.ScopeRead, "api_key", "")
	if code != http.StatusOK {
		t.Errorf("empty scope set on a read = %d, want 200", code)
	}
}
