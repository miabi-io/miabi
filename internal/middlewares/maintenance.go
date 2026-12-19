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
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/config"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/auth"
	"github.com/miabi-io/miabi/internal/services/maintenance"
	"github.com/miabi-io/miabi/internal/services/session"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

const apiV1 = "/api/v1"

// Prefixes under /api/v1 that stay open in full maintenance: sign-in, probes, the admin console and the machine-to-machine APIs.
var maintenanceOpen = []string{
	"/auth", "/healthz", "/readyz", "/info", "/metrics", "/admin", "/system", "/billing", "/migration",
}

// MaintenanceError is the 503 a gated request receives; clients key on its code.
type MaintenanceError struct {
	Level   models.MaintenanceLevel
	Text    string
	EndsAt  *time.Time
	Started time.Time
}

func (e *MaintenanceError) Error() string   { return string(e.Level) }
func (e *MaintenanceError) Code() string    { return "PLATFORM_MAINTENANCE" }
func (e *MaintenanceError) Message() string { return e.Text }

type MaintenanceGate struct {
	Config   *config.Config
	Service  *maintenance.Service
	APIKeys  *auth.APIKeyService
	Users    *repositories.UserRepository
	Sessions *session.Store
}

// Maintenance runs ahead of per-route auth, so it resolves platform admins itself.
func Maintenance(g MaintenanceGate) okapi.Middleware {
	secret := []byte(g.Config.JWTSecret)
	return func(c *okapi.Context) error {
		w := g.Service.Active()
		if w == nil {
			return c.Next()
		}
		req := c.Request()
		if maintenancePasses(w.Level, req.Method, req.URL.Path) {
			return c.Next()
		}
		if len(w.AllowIPs) > 0 && ipAllowed(w.AllowIPs, c.RealIP()) {
			return c.Next()
		}
		if g.isPlatformAdmin(c, secret) {
			return c.Next()
		}
		msg := w.Message
		if msg == "" {
			msg = maintenance.DefaultMessage
		}
		c.SetHeader("Retry-After", strconv.Itoa(retryAfter(w.EndsAt, time.Now())))
		c.SetHeader("X-Miabi-Maintenance", string(w.Level))
		return c.AbortWithError(http.StatusServiceUnavailable, &MaintenanceError{Level: w.Level, Text: msg, EndsAt: w.EndsAt, Started: w.StartsAt})
	}
}

func maintenancePasses(level models.MaintenanceLevel, method, path string) bool {
	rel, ok := strings.CutPrefix(path, apiV1)
	if !ok {
		return true
	}
	for _, p := range maintenanceOpen {
		if rel == p || strings.HasPrefix(rel, p+"/") {
			return true
		}
	}
	// Signed push webhooks are accepted; with work paused, what they start waits in the paused queues.
	if method == http.MethodPost && strings.HasPrefix(rel, "/workspaces/") && strings.HasSuffix(rel, "/webhook") {
		return true
	}
	if level == models.MaintenanceReadOnly {
		return safeMethod(method) || ReadOnlyPost(method, path)
	}
	return false
}

func retryAfter(endsAt *time.Time, now time.Time) int {
	if endsAt == nil {
		return 300
	}
	secs := int(math.Ceil(endsAt.Sub(now).Seconds()))
	if secs < 30 {
		return 30
	}
	return secs
}

func (g MaintenanceGate) isPlatformAdmin(c *okapi.Context, secret []byte) bool {
	raw := bearerToken(c)
	if raw == "" {
		if ck, err := c.Cookie(SessionCookieName); err == nil {
			raw = strings.TrimSpace(ck)
		}
	}
	if raw == "" {
		return false
	}
	if strings.HasPrefix(raw, "mb_") {
		return g.adminKey(c, raw)
	}
	return g.adminSession(c, raw, secret)
}

// Only an account-wide, general-purpose key with the admin scope counts, the same bar as the admin routes.
func (g MaintenanceGate) adminKey(c *okapi.Context, raw string) bool {
	if g.APIKeys == nil {
		return false
	}
	key, err := g.APIKeys.Verify(raw)
	if err != nil || key.Purpose() != models.KeyPurposeGeneral || key.WorkspaceID != nil || key.ApplicationID != nil || key.Ephemeral {
		return false
	}
	if !ipAllowed(key.AllowedIPs, c.RealIP()) {
		return false
	}
	scoped := false
	for _, s := range key.Scopes {
		if s == models.ScopeAdmin || s == "*" {
			scoped = true
		}
	}
	return scoped && g.activeAdmin(key.UserID)
}

func (g MaintenanceGate) adminSession(c *okapi.Context, raw string, secret []byte) bool {
	// Pin HMAC to close the alg-confusion attack (alg:none or an asymmetric alg).
	token, err := jwt.Parse(raw, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return secret, nil
	}, jwt.WithAudience("miabi"))
	if err != nil || !token.Valid {
		return false
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return false
	}
	if g.Sessions != nil {
		jti, _ := claims["jti"].(string)
		if jti == "" || g.Sessions.IsRevoked(c.Request().Context(), jti) {
			return false
		}
	}
	if g.Users == nil {
		return false
	}
	user, err := checkSessionUser(g.Users, secret, claims)
	return err == nil && user.IsAdmin()
}

func (g MaintenanceGate) activeAdmin(id uint) bool {
	if g.Users == nil {
		return false
	}
	u, err := g.Users.FindByID(id)
	return err == nil && u.Active && u.IsAdmin()
}
