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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/config"
	"github.com/miabi-io/miabi/internal/error_handlers"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/auth"
	"github.com/miabi-io/miabi/internal/services/maintenance"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

func TestMaintenancePasses(t *testing.T) {
	cases := []struct {
		level  models.MaintenanceLevel
		method string
		path   string
		want   bool
	}{
		{models.MaintenanceFull, http.MethodPost, "/api/v1/auth/login", true},
		{models.MaintenanceFull, http.MethodGet, "/api/v1/admin/maintenance", true},
		{models.MaintenanceFull, http.MethodPost, "/api/v1/billing/workspaces", true},
		{models.MaintenanceFull, http.MethodGet, "/api/v1/info", true},
		{models.MaintenanceFull, http.MethodGet, "/api/v1/workspaces", false},
		{models.MaintenanceFull, http.MethodGet, "/api/v1/workspaces/3/apps/auth/", false},
		{models.MaintenanceFull, http.MethodGet, "/api/v1/administrators", false},
		{models.MaintenanceFull, http.MethodPost, "/api/v1/workspaces/3/pipelines/4/webhook", true},
		{models.MaintenanceFull, http.MethodGet, "/api/v1/workspaces/3/pipelines/4/webhook", false},
		{models.MaintenanceReadOnly, http.MethodGet, "/api/v1/workspaces/3/apps", true},
		{models.MaintenanceReadOnly, http.MethodPost, "/api/v1/workspaces/3/apps", false},
		{models.MaintenanceReadOnly, http.MethodDelete, "/api/v1/workspaces/3/apps/9", false},
		{models.MaintenanceFull, http.MethodGet, "/registry/v2/", true},
	}
	for _, tc := range cases {
		if got := maintenancePasses(tc.level, tc.method, tc.path); got != tc.want {
			t.Errorf("%s %s %s = %v, want %v", tc.level, tc.method, tc.path, got, tc.want)
		}
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Now()
	if got := retryAfter(nil, now); got != 300 {
		t.Errorf("open-ended = %d, want 300", got)
	}
	end := now.Add(10 * time.Minute)
	if got := retryAfter(&end, now); got != 600 {
		t.Errorf("10 minutes = %d, want 600", got)
	}
	past := now.Add(-time.Minute)
	if got := retryAfter(&past, now); got != 30 {
		t.Errorf("overdue = %d, want 30", got)
	}
}

func TestMaintenanceGate(t *testing.T) {
	h := newSessionHarness(t)
	if err := h.db.AutoMigrate(&models.MaintenanceWindow{}, &models.APIKey{}); err != nil {
		t.Fatal(err)
	}
	svc := maintenance.NewService(repositories.NewMaintenanceRepository(h.db), "")
	keys := auth.NewAPIKeyService(repositories.NewAPIKeyRepository(h.db))
	app := okapi.New().WithErrorHandler(errorhandlers.CustomErrorHandler())
	app.Use(Maintenance(MaintenanceGate{Config: &config.Config{JWTSecret: testSecret}, Service: svc, APIKeys: keys, Users: h.users}))
	app.Get("/api/v1/workspaces", func(c *okapi.Context) error { return c.JSON(http.StatusOK, nil) })

	admin := h.user(t, "admin@example.com", "x")
	admin.Role = models.SystemRoleAdmin
	if err := h.db.Save(admin).Error; err != nil {
		t.Fatal(err)
	}
	user := h.user(t, "user@example.com", "y")
	adminTok, _, _ := h.auth.IssueToken(admin)
	userTok, _, _ := h.auth.IssueToken(user)
	adminKey, _, err := keys.Create(admin.ID, nil, "ops", nil, []string{models.ScopeAdmin}, nil)
	if err != nil {
		t.Fatal(err)
	}
	readKey, _, err := keys.Create(admin.ID, nil, "read", nil, []string{models.ScopeRead}, nil)
	if err != nil {
		t.Fatal(err)
	}
	userKey, _, err := keys.Create(user.ID, nil, "ops", nil, []string{models.ScopeAdmin}, nil)
	if err != nil {
		t.Fatal(err)
	}

	call := func(header, cookie string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces", nil)
		if header != "" {
			req.Header.Set("Authorization", "Bearer "+header)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: cookie})
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		return rec
	}
	if rec := call(userTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("no window: %d, want 200", rec.Code)
	}
	if _, err := svc.Start(context.Background(), maintenance.Input{Level: models.MaintenanceFull, Message: "Back at noon"}, maintenance.Actor{}); err != nil {
		t.Fatal(err)
	}
	rec := call(userTok, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("user session: %d, want 503", rec.Code)
	}
	if rec.Header().Get("X-Miabi-Maintenance") != "full" || rec.Header().Get("Retry-After") != "300" {
		t.Errorf("headers = %v", rec.Header())
	}
	for _, want := range []string{`"code":"PLATFORM_MAINTENANCE"`, `"message":"Back at noon"`, `"error":"full"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("body %s lacks %s", rec.Body.String(), want)
		}
	}
	for name, tc := range map[string]struct {
		header, cookie string
		want           int
	}{
		"admin session header": {adminTok, "", http.StatusOK},
		"admin session cookie": {"", adminTok, http.StatusOK},
		"admin key":            {adminKey, "", http.StatusOK},
		"admin read-only key":  {readKey, "", http.StatusServiceUnavailable},
		"user admin-scope key": {userKey, "", http.StatusServiceUnavailable},
		"anonymous":            {"", "", http.StatusServiceUnavailable},
		"forged token":         {"a.b.c", "", http.StatusServiceUnavailable},
	} {
		if rec := call(tc.header, tc.cookie); rec.Code != tc.want {
			t.Errorf("%s: %d, want %d", name, rec.Code, tc.want)
		}
	}
}
