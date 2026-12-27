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
	"sync/atomic"
	"testing"
	"time"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// A streaming handler must see its request context end once the member is demoted.
func TestLiveAccessEndsStreamOnDemotion(t *testing.T) {
	var current atomic.Value
	current.Store(models.WorkspaceRoleAdmin)
	roleOf := func(uint, uint) (models.WorkspaceRole, error) { return current.Load().(models.WorkspaceRole), nil }
	live := &LiveAccess{Every: 10 * time.Millisecond}

	app := okapi.New()
	seed := func(c *okapi.Context) error {
		c.Set(CtxUserID, 7)
		c.Set(CtxWorkspaceID, 3)
		stop := live.watch(c, roleOf, models.WorkspaceRoleAdmin)
		defer stop()
		return c.Next()
	}
	var cause error
	app.Get("/stream", func(c *okapi.Context) error {
		select {
		case <-c.Request().Context().Done():
			cause = context.Cause(c.Request().Context())
		case <-time.After(2 * time.Second):
		}
		return nil
	}, okapi.UseMiddleware(seed))

	go func() {
		time.Sleep(50 * time.Millisecond)
		current.Store(models.WorkspaceRoleViewer)
	}()
	app.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/stream", nil))
	if !errors.Is(cause, ErrAccessRevoked) {
		t.Fatalf("stream ended with cause %v, want ErrAccessRevoked", cause)
	}
}

func TestLiveAccessKeepsStreamWhileAccessHolds(t *testing.T) {
	roleOf := func(uint, uint) (models.WorkspaceRole, error) { return models.WorkspaceRoleOwner, nil }
	live := &LiveAccess{Every: 5 * time.Millisecond}
	if err := live.still(context.Background(), roleOf, liveGrant{workspaceID: 1, userID: 1, rank: models.WorkspaceRoleAdmin.Rank()}); err != nil {
		t.Fatalf("a promotion is not a revocation: %v", err)
	}
	gone := func(uint, uint) (models.WorkspaceRole, error) { return "", errors.New("not a member") }
	if err := live.still(context.Background(), gone, liveGrant{rank: 1}); !errors.Is(err, ErrAccessRevoked) {
		t.Fatalf("removed member: %v", err)
	}
}

func TestAdminStreamEndsWhenAdminIsRemoved(t *testing.T) {
	for name, change := range map[string]map[string]any{
		"demoted":  {"role": models.SystemRoleUser},
		"disabled": {"active": false},
	} {
		t.Run(name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			// Shared-cache SQLite fails a write while the poller reads on another connection.
			sqlDB.SetMaxOpenConns(1)
			if err := db.AutoMigrate(&models.User{}); err != nil {
				t.Fatal(err)
			}
			admin := &models.User{Email: "admin@acme.test", PasswordHash: "x", Role: models.SystemRoleAdmin, Active: true}
			if err := db.Create(admin).Error; err != nil {
				t.Fatal(err)
			}
			users := repositories.NewUserRepository(db)
			live := &LiveAccess{Users: users, Every: 10 * time.Millisecond}
			app := okapi.New()
			seed := func(c *okapi.Context) error {
				c.Set(CtxUserID, int(admin.ID))
				c.Set(CtxAuthMethod, "jwt")
				return c.Next()
			}
			var early, cause error
			app.Get("/admin/stream", func(c *okapi.Context) error {
				time.Sleep(50 * time.Millisecond)
				early = c.Request().Context().Err()
				if err := db.Model(admin).Updates(change).Error; err != nil {
					return err
				}
				select {
				case <-c.Request().Context().Done():
					cause = context.Cause(c.Request().Context())
				case <-time.After(2 * time.Second):
				}
				return nil
			}, okapi.UseMiddleware(seed), okapi.UseMiddleware(RequireSystemAdmin(users, nil, live)))
			app.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/admin/stream", nil))
			if early != nil {
				t.Fatalf("the stream ended while the admin still held access: %v", early)
			}
			if !errors.Is(cause, ErrAccessRevoked) {
				t.Fatalf("stream ended with cause %v, want ErrAccessRevoked", cause)
			}
		})
	}
}
