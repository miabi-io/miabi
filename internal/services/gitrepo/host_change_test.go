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

package gitrepo

import (
	"errors"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

func withToken(t *testing.T, svc *Service) {
	t.Helper()
	if _, err := svc.Update(1, 1, Input{URL: "https://github.com/acme/api", AuthType: models.GitAuthToken, Secret: "ghp_admin"}); err != nil {
		t.Fatalf("store token: %v", err)
	}
}

func TestUpdateHostChangeNeedsSecret(t *testing.T) {
	svc, _ := newUpdateService(t)
	withToken(t, svc)
	_, err := svc.Update(1, 1, Input{URL: "https://attacker.example/x/y", AuthType: models.GitAuthToken})
	if !errors.Is(err, ErrURLChangeNeedsSecret) {
		t.Fatalf("host change without a secret: got %v", err)
	}
	if _, err := svc.Update(1, 1, Input{URL: "https://github.com/acme/api-v2", AuthType: models.GitAuthToken}); err != nil {
		t.Fatalf("same-host move should keep the credential: %v", err)
	}
	if _, err := svc.Update(1, 1, Input{URL: "https://gitlab.com/acme/api", AuthType: models.GitAuthToken, Secret: "glpat_new"}); err != nil {
		t.Fatalf("host change with a new secret: %v", err)
	}
}

func TestCloneURLAuthRefusesForeignHost(t *testing.T) {
	svc, _ := newUpdateService(t)
	withToken(t, svc)
	id := uint(1)
	if _, _, err := svc.CloneURLAuth(1, "https://attacker.example/acme/api", &id); !errors.Is(err, ErrCredentialHostMismatch) {
		t.Fatalf("foreign host: got %v", err)
	}
	if _, _, err := svc.CloneURLAuth(1, "https://github.com/acme/other", &id); err != nil {
		t.Fatalf("same host: %v", err)
	}
}

func TestSameHost(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"https://github.com/a/b.git", "https://GitHub.com/c/d", true},
		{"git@github.com:a/b.git", "https://github.com/a/b", true},
		{"https://github.com/a/b", "https://github.com.attacker.example/a/b", false},
		{"https://git.corp:8443/a", "https://git.corp/a", false},
		{"https://user@github.com/a", "https://github.com/a", true},
		{"", "https://github.com/a", false},
	} {
		if got := SameHost(tc.a, tc.b); got != tc.want {
			t.Errorf("SameHost(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}
