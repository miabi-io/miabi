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

package remote

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/miabi-io/miabi/internal/services/marketplace/manifest"
)

type catalogServer struct {
	srv           *httptest.Server
	manifestHits  atomic.Int32
	catalogHits   atomic.Int32
	failManifests bool
}

func newCatalogServer(t *testing.T, etag string) *catalogServer {
	t.Helper()
	cs := &catalogServer{}
	digest := manifest.Digest([]byte(sampleManifest))
	cs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == catalogPath:
			cs.catalogHits.Add(1)
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etag)
			_, _ = w.Write([]byte(`{"etag":` + etag + `,"templates":[{"name":"cooltool","source":"community","verified":true,"installs":42,"active":7,` +
				`"releases":[{"version":"1.2.0","digest":"` + digest + `","manifest_url":"https://evil.example/x"}]}]}`))
		case r.URL.Path == "/v1/templates/cooltool/versions/1.2.0/manifest":
			cs.manifestHits.Add(1)
			if cs.failManifests {
				http.Error(w, "boom", http.StatusBadGateway)
				return
			}
			_, _ = w.Write([]byte(sampleManifest))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(cs.srv.Close)
	return cs
}

func TestCatalogSyncCarriesPopularityAndReusesManifests(t *testing.T) {
	cs := newCatalogServer(t, `"c1"`)
	s := New(cs.srv.URL, nil)
	if err := s.Sync(context.Background()); err != nil {
		t.Fatalf("sync: %v", err)
	}
	tpls := s.Templates()
	if len(tpls) != 1 || !tpls[0].Verified || tpls[0].Installs != 42 || tpls[0].Active != 7 || tpls[0].Source != SourceCommunity {
		t.Fatalf("unexpected templates: %+v", tpls)
	}
	if _, _, ok := s.Manifest("cooltool", "1.2.0"); !ok {
		t.Fatal("manifest did not resolve")
	}

	s.mu.Lock()
	s.etag = ""
	s.mu.Unlock()
	if err := s.Sync(context.Background()); err != nil {
		t.Fatalf("second sync: %v", err)
	}
	if n := cs.manifestHits.Load(); n != 1 {
		t.Fatalf("a manifest already held was fetched again: %d manifest requests", n)
	}
}

func TestCatalogSyncDropsVersionsItCannotFetch(t *testing.T) {
	cs := newCatalogServer(t, `"c1"`)
	cs.failManifests = true
	s := New(cs.srv.URL, nil)
	if err := s.Sync(context.Background()); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if len(s.Templates()) != 0 {
		t.Fatalf("a version without its manifest must be dropped: %+v", s.Templates())
	}
}

func TestCatalogFallsBackToExport(t *testing.T) {
	srv, hits := exportServer(t, `"v1"`, false)
	s := New(srv.URL, nil)
	for range 2 {
		if err := s.Sync(context.Background()); err != nil {
			t.Fatalf("sync: %v", err)
		}
	}
	if len(s.Templates()) != 1 || *hits != 2 {
		t.Fatalf("templates=%d export hits=%d", len(s.Templates()), *hits)
	}
	if !s.client.exportOnly.Load() {
		t.Fatal("a server without /v1/catalog should stay on /v1/export")
	}
}

func TestStaticJSONNeverAsksForCatalog(t *testing.T) {
	c := NewClient("https://cdn.example/export.json")
	if c.base != "" || !strings.HasSuffix(c.url, "export.json") {
		t.Fatalf("base=%q url=%q", c.base, c.url)
	}
}
