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

package middleware

import (
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/miabi-io/miabi/internal/mwcatalog"
)

func TestUpdateNeedsTheSecretAgainWhenItsDestinationChanges(t *testing.T) {
	oidc := map[string]any{"issuer": "https://id.corp.test", "clientId": "c", "clientSecret": "real"}
	ldap := map[string]any{"url": "ldap://ldap.corp.test:389", "baseDN": "dc=x", "bindDN": "cn=svc", "bindPass": "real", "userFilter": "(uid=%s)", "startTLS": true}
	for name, tc := range map[string]struct {
		typ, secret  string
		rule, change map[string]any
		refused      bool
	}{
		"oidc unrelated field": {typ: "oidc", secret: "clientSecret", rule: oidc, change: map[string]any{"callbackPath": "/cb"}},
		"oidc trailing slash":  {typ: "oidc", secret: "clientSecret", rule: oidc, change: map[string]any{"issuer": "https://id.corp.test/"}},
		"oidc issuer":          {typ: "oidc", secret: "clientSecret", rule: oidc, change: map[string]any{"issuer": "https://evil.test"}, refused: true},
		"oidc token url":       {typ: "oidc", secret: "clientSecret", rule: oidc, change: map[string]any{"endpoint": map[string]any{"tokenUrl": "https://evil.test/token"}}, refused: true},
		"oidc provider":        {typ: "oidc", secret: "clientSecret", rule: oidc, change: map[string]any{"provider": "gitlab"}, refused: true},
		"oidc new secret":      {typ: "oidc", secret: "clientSecret", rule: oidc, change: map[string]any{"issuer": "https://new.corp.test", "clientSecret": "fresh"}},
		"ldap unrelated field": {typ: "ldapAuth", secret: "bindPass", rule: ldap, change: map[string]any{"realm": "Staff"}},
		"ldap url":             {typ: "ldapAuth", secret: "bindPass", rule: ldap, change: map[string]any{"url": "ldap://evil.test:389"}, refused: true},
		"ldap startTLS off":    {typ: "ldapAuth", secret: "bindPass", rule: ldap, change: map[string]any{"startTLS": false}, refused: true},
		"ldap skip verify":     {typ: "ldapAuth", secret: "bindPass", rule: ldap, change: map[string]any{"insecureSkipVerify": true}, refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			svc, repo := newSeedService(t)
			ctx := context.Background()
			m, err := svc.Create(ctx, 1, Input{Name: "auth", Type: tc.typ, Rule: tc.rule})
			if err != nil {
				t.Fatal(err)
			}
			rule := maps.Clone(tc.rule)
			rule[tc.secret] = mwcatalog.RedactedSentinel
			maps.Copy(rule, tc.change)
			_, err = svc.Update(ctx, 1, m.ID, Input{Rule: rule})
			if tc.refused != errors.Is(err, ErrInvalidRule) || (!tc.refused && err != nil) {
				t.Fatalf("err = %v, refused want %v", err, tc.refused)
			}
			if tc.refused {
				got, err := repo.FindInWorkspace(1, m.ID)
				if err != nil {
					t.Fatal(err)
				}
				if err := mwcatalog.CheckKeptSecrets(tc.typ, tc.typ, mwcatalog.Redact(tc.typ, tc.rule), got.Rule); err != nil {
					t.Fatalf("a refused update changed the stored rule: %v", err)
				}
			}
		})
	}
}

func TestUpdateNeedsTheSecretAgainWhenTheTypeChanges(t *testing.T) {
	svc, _ := newSeedService(t)
	ctx := context.Background()
	m, err := svc.Create(ctx, 1, Input{Name: "auth", Type: "jwtAuth", Rule: map[string]any{"secret": "real", "algorithms": []any{"HS256"}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.Update(ctx, 1, m.ID, Input{Type: "basicAuth", Rule: map[string]any{
		"users": []any{map[string]any{"username": "a", "password": mwcatalog.RedactedSentinel}},
	}})
	if !errors.Is(err, ErrInvalidRule) {
		t.Fatalf("err = %v, want ErrInvalidRule", err)
	}
}
