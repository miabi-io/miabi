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
	"strings"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/models"
)

// Names the missing scope so a client can tell which scope its key needs.
const ScopeViolationHeader = "X-Miabi-Scope-Required"

// ScopeViolation describes a request whose API key did not carry the scope its route requires.
type ScopeViolation struct {
	UserID   uint
	KeyID    uint
	Required string
	Granted  []string
	Method   string
	Path     string
	IP       string
}

// RequireScope applies to API-key callers only; sessions are governed by workspace RBAC.
func RequireScope(required string, report func(ScopeViolation)) okapi.Middleware {
	if required == "" {
		return func(c *okapi.Context) error { return c.Next() }
	}
	return func(c *okapi.Context) error {
		if c.GetString(CtxAuthMethod) != "api_key" {
			return c.Next()
		}
		granted := splitScopes(c.GetString(CtxAPIKeyScopes))
		if models.ScopeSatisfies(granted, required) {
			return c.Next()
		}
		if report != nil {
			report(ScopeViolation{
				UserID:   UserID(c),
				KeyID:    APIKeyID(c),
				Required: required,
				Granted:  granted,
				Method:   c.Request().Method,
				Path:     c.Request().URL.Path,
				IP:       c.RealIP(),
			})
		}
		c.SetHeader(ScopeViolationHeader, required)
		return c.AbortForbidden("API key missing required scope: " + required)
	}
}

func splitScopes(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
