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
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/elevation"
	"github.com/redis/go-redis/v9"
)

type oneUser struct{ u *models.User }

func (o oneUser) FindByID(id uint) (*models.User, error) {
	if o.u == nil || o.u.ID != id {
		return nil, errors.New("not found")
	}
	return o.u, nil
}

// Exec, reveal and the database shell are GETs, so a read of the system workspace needs the unlock too.
func TestSystemWorkspaceReadNeedsUnlock(t *testing.T) {
	mr := miniredis.RunT(t)
	gate := elevation.NewService(redis.NewClient(&redis.Options{Addr: mr.Addr()}), nil, okFactor{}, true)
	admin := &models.User{ID: 1, Role: models.SystemRoleAdmin, TwoFactorEnabled: true}
	unlock := &SystemUnlock{Users: oneUser{admin}, Gate: gate}

	call := func(token string) int {
		app := okapi.New()
		app.Get("/api/v1/workspaces/system/apps/1/exec", func(c *okapi.Context) error {
			return c.JSON(http.StatusOK, map[string]string{"ok": "1"})
		}, okapi.UseMiddleware(func(c *okapi.Context) error {
			c.Set(CtxAuthMethod, "jwt")
			c.Set(ctxJTI, "jti-1")
			if err := unlock.check(c, admin.ID); err != nil {
				return c.AbortForbidden(err.Error(), err)
			}
			return c.Next()
		}))
		req := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/system/apps/1/exec", nil)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: elevation.CookieName, Value: token})
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := call(""); code != http.StatusForbidden {
		t.Fatalf("exec without an unlock: %d, want 403", code)
	}
	token, _, err := gate.Elevate(context.Background(), admin, "jti-1", time.Now().Add(time.Hour), "123456")
	if err != nil {
		t.Fatal(err)
	}
	if code := call(token); code != http.StatusOK {
		t.Fatalf("exec with an unlock: %d", code)
	}
}
