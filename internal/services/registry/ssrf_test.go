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

package registry

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/miabi-io/miabi/internal/services/crypto"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

func hostOf(srv *httptest.Server) string { return strings.TrimPrefix(srv.URL, "https://") }

// internalTarget counts hits on a plaintext loopback server that must never be reached.
func internalTarget(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestCheckRegistryAuthBlocksInternalTargets(t *testing.T) {
	client := newTestClient(false)
	for _, server := range []string{"127.0.0.1:5000", "169.254.169.254", "[::1]:443", "10.0.0.5:6379", "localhost:5000"} {
		err := checkRegistryAuth(context.Background(), client, server, "u", "p")
		if !errors.Is(err, ErrTargetBlocked) {
			t.Errorf("server %q: err = %v, want ErrTargetBlocked", server, err)
		}
	}
}

func TestCheckRegistryAuthRejectsPlainHTTPRealm(t *testing.T) {
	target, hits := internalTarget(t)
	reg := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Www-Authenticate", `Bearer realm="`+target.URL+`/internal",service="svc"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer reg.Close()

	err := checkRegistryAuth(context.Background(), reg.Client(), hostOf(reg), "u", "p")
	if err == nil || !strings.Contains(err.Error(), "https required") {
		t.Fatalf("err = %v, want an https-required rejection", err)
	}
	if hits.Load() != 0 {
		t.Errorf("internal target received %d requests, want 0", hits.Load())
	}
}

func TestCheckRegistryAuthRefusesDowngradeRedirect(t *testing.T) {
	target, hits := internalTarget(t)
	reg := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/internal", http.StatusFound)
	}))
	defer reg.Close()

	client := newTestClient(false)
	client.Transport = reg.Client().Transport
	err := checkRegistryAuth(context.Background(), client, hostOf(reg), "u", "p")
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("err = %v, want ErrUnreachable", err)
	}
	if hits.Load() != 0 {
		t.Errorf("internal target received %d requests, want 0", hits.Load())
	}
}

func TestCheckRegistryAuthHidesTransportDetail(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	host := hostOf(srv)
	client := srv.Client()
	srv.Close()

	err := checkRegistryAuth(context.Background(), client, host, "u", "p")
	if !errors.Is(err, ErrUnreachable) || strings.Contains(err.Error(), "refused") {
		t.Fatalf("err = %v, want bare ErrUnreachable", err)
	}
}

func TestCheckRegistryAuthTokenFlow(t *testing.T) {
	var realmAuth string
	var reg *httptest.Server
	reg = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			realmAuth = r.Header.Get("Authorization")
			return
		}
		w.Header().Set("Www-Authenticate", `Bearer realm="`+reg.URL+`/token",service="svc"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer reg.Close()

	if err := checkRegistryAuth(context.Background(), reg.Client(), hostOf(reg), "u", "p"); err != nil {
		t.Fatalf("https realm: %v", err)
	}
	if !strings.HasPrefix(realmAuth, "Basic ") {
		t.Errorf("token request Authorization = %q, want Basic credentials", realmAuth)
	}
}

func TestUpdateServerChangeRequiresSecret(t *testing.T) {
	crypto.Init("test-master-key-for-registry-ssrf")
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// The uid default gen_random_uuid() is Postgres-only, so the sqlite table is created by hand.
	err = db.Exec(`CREATE TABLE registries (
		uid TEXT, id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL,
		name TEXT NOT NULL, display_name TEXT, server TEXT, username TEXT,
		secret TEXT NOT NULL, secret_ref TEXT, metadata TEXT, annotations TEXT,
		created_at datetime, updated_at datetime)`).Error
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(repositories.NewRegistryRepository(db))
	reg, err := s.Create(1, Input{Name: "ghcr", Server: "ghcr.io", Username: "bot", Secret: "ghp_admin"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Update(1, reg.ID, Input{Server: "attacker.example", Username: "bot"}); !errors.Is(err, ErrServerChangeNeedsSecret) {
		t.Fatalf("repoint without secret: err = %v, want ErrServerChangeNeedsSecret", err)
	}
	if _, err := s.Update(1, reg.ID, Input{Server: "https://ghcr.io/", Username: "bot2"}); err != nil {
		t.Errorf("same server without secret: %v", err)
	}
	if _, err := s.Update(1, reg.ID, Input{Server: "registry.example", Username: "bot", Secret: "new"}); err != nil {
		t.Errorf("repoint with a new secret: %v", err)
	}
}
