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

package route

import (
	"errors"
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/proxy"
)

type fakeCertStore struct {
	certs    map[uint]*models.Certificate
	resolves int
}

func (f *fakeCertStore) Get(_, id uint) (*models.Certificate, error) {
	if c, ok := f.certs[id]; ok {
		return c, nil
	}
	return nil, errors.New("not found")
}

func (f *fakeCertStore) Resolve(_, id uint) (string, string, error) {
	f.resolves++
	c, ok := f.certs[id]
	if !ok {
		return "", "", errors.New("not found")
	}
	return c.CertPEM, "KEY", nil
}

func ptr(v uint) *uint { return &v }

func certFixture() (*Service, *fakeCertStore, []models.Domain) {
	store := &fakeCertStore{certs: map[uint]*models.Certificate{
		1: {ID: 1, WorkspaceID: 1, Name: "shop-wildcard", CertPEM: "SHOP", CommonName: "shop.example.com", DNSNames: []string{"shop.example.com", "*.shop.example.com"}},
		2: {ID: 2, WorkspaceID: 1, Name: "own", CertPEM: "OWN", DNSNames: []string{"api.shop.example.com"}},
		3: {ID: 3, WorkspaceID: 1, Name: "other", CertPEM: "OTHER", DNSNames: []string{"*.other.io"}},
		4: {ID: 4, WorkspaceID: 1, Name: "issuing", RequestedNames: []string{"pending.io"}},
		5: {ID: 5, WorkspaceID: 1, Name: "apex", CertPEM: "APEX", DNSNames: []string{"*.example.com"}},
	}}
	domains := []models.Domain{
		{ID: 10, WorkspaceID: 1, Name: "shop.example.com", Verified: true, CertificateID: ptr(1)},
		{ID: 11, WorkspaceID: 1, Name: "other.io", Verified: true, CertificateID: ptr(3)},
		{ID: 12, WorkspaceID: 1, Name: "plain.io", Verified: true},
		{ID: 13, WorkspaceID: 1, Name: "pending.io", Verified: true, CertificateID: ptr(4)},
		{ID: 14, WorkspaceID: 1, Name: "example.com", Verified: true, CertificateID: ptr(5)},
		{ID: 15, WorkspaceID: 1, Name: "nested.example.com", Verified: true},
	}
	return &Service{certs: store}, store, domains
}

func TestResolveCertPrecedence(t *testing.T) {
	s, _, domains := certFixture()
	route := func(mode models.RouteTLSMode, hosts ...string) *models.Route {
		return &models.Route{WorkspaceID: 1, TLSMode: mode, Hosts: hosts}
	}
	withCert := route(models.RouteTLSCustom, "api.shop.example.com")
	withCert.CertificateID = ptr(2)
	withProvider := route(models.RouteTLSACME, "api.shop.example.com")
	withProvider.TLSProvider = "internal-ca"
	generated := route(models.RouteTLSACME, "api.shop.example.com")
	generated.Generated = true

	cases := []struct {
		name         string
		rt           *models.Route
		cert, source string
		note         string
	}{
		{"tls off", route(models.RouteTLSNone, "shop.example.com"), "", "", ""},
		{"own certificate wins", withCert, "own", CertFromRoute, ""},
		{"explicit provider beats the domain", withProvider, "", "", ""},
		{"generated routes are untouched", generated, "", "", ""},
		{"apex and one label inherit", route(models.RouteTLSACME, "shop.example.com", "api.shop.example.com"), "shop-wildcard", CertFromDomain, ""},
		{"empty mode reads as acme", route("", "api.shop.example.com"), "shop-wildcard", CertFromDomain, ""},
		{"two labels deep falls through", route(models.RouteTLSACME, "a.b.shop.example.com"), "", "", "does not cover a.b.shop.example.com"},
		{"two certificates fall through", route(models.RouteTLSACME, "api.shop.example.com", "www.other.io"), "", "", "different certificates"},
		{"half without a certificate falls through", route(models.RouteTLSACME, "api.shop.example.com", "www.plain.io"), "", "", "without a certificate"},
		{"no domain certificate", route(models.RouteTLSACME, "www.plain.io"), "", "", ""},
		{"not issued yet", route(models.RouteTLSACME, "pending.io"), "", "", "not issued yet"},
		{"the most specific domain decides", route(models.RouteTLSACME, "api.nested.example.com"), "", "", ""},
		{"parent domain certificate", route(models.RouteTLSACME, "www.example.com"), "apex", CertFromDomain, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ch := s.resolveCert(tc.rt, domains, certCache{})
			name := ""
			if ch.cert != nil {
				name = ch.cert.Name
			}
			if name != tc.cert || ch.source != tc.source {
				t.Errorf("got %q from %q, want %q from %q", name, ch.source, tc.cert, tc.source)
			}
			if (tc.note == "") != (ch.note == "") || !strings.Contains(ch.note, tc.note) {
				t.Errorf("note = %q, want %q", ch.note, tc.note)
			}
		})
	}
}

func TestDomainCertificateRendersOncePerSync(t *testing.T) {
	s, store, domains := certFixture()
	s.externalCerts = &fakeExternalCerts{usable: map[uint]bool{1: true}}
	cache, ext := certCache{}, map[uint]externalCert{}
	app := &models.Application{ClusterID: 1}
	for _, h := range []string{"a.shop.example.com", "b.shop.example.com", "shop.example.com"} {
		rr := proxy.RenderedRoute{TLSProvider: "letsencrypt"}
		s.applyServedCert(&rr, &models.Route{WorkspaceID: 1, TLSMode: models.RouteTLSACME, Hosts: []string{h}}, app, domains, cache, ext)
		if len(rr.Certs) != 1 || rr.Certs[0].CertPEM != "SHOP" || rr.TLSProvider != "" {
			t.Fatalf("%s rendered %+v, want the domain certificate and no provider", h, rr)
		}
	}
	if store.resolves != 1 {
		t.Errorf("resolved the shared certificate %d times, want 1", store.resolves)
	}

	gen := proxy.RenderedRoute{TLSProvider: "letsencrypt"}
	s.applyServedCert(&gen, &models.Route{WorkspaceID: 1, Generated: true, Hosts: []string{"x.shop.example.com"}}, app, domains, cache, ext)
	if len(gen.Certs) != 1 || gen.Certs[0].CertPEM != "WILDCARD" {
		t.Errorf("generated route = %+v, want the cluster certificate", gen)
	}

	fallback := proxy.RenderedRoute{TLSProvider: "letsencrypt"}
	s.applyServedCert(&fallback, &models.Route{WorkspaceID: 1, TLSMode: models.RouteTLSACME, Hosts: []string{"a.b.shop.example.com"}}, app, domains, cache, ext)
	if len(fallback.Certs) != 0 || fallback.TLSProvider != "letsencrypt" {
		t.Errorf("uncovered route = %+v, want gateway ACME", fallback)
	}
}

func TestApplyCertRefusesAnotherWorkspacesCertificate(t *testing.T) {
	s, _, _ := certFixture()
	foreign := &models.Route{WorkspaceID: 2, TLSMode: models.RouteTLSCustom, CertificateID: ptr(2)}
	if err := s.applyCert(foreign, Input{}); !errors.Is(err, ErrCertNotFound) {
		t.Fatalf("workspace 2 pointing at workspace 1's certificate: got %v, want ErrCertNotFound", err)
	}
	own := &models.Route{WorkspaceID: 1, TLSMode: models.RouteTLSCustom, CertificateID: ptr(2)}
	if err := s.applyCert(own, Input{}); err != nil {
		t.Fatalf("own certificate: %v", err)
	}
}

func TestCertCacheIsPerWorkspace(t *testing.T) {
	s, _, _ := certFixture()
	cache := certCache{}
	owner := &models.Route{WorkspaceID: 1, TLSMode: models.RouteTLSCustom, CertificateID: ptr(2)}
	thief := &models.Route{WorkspaceID: 2, TLSMode: models.RouteTLSCustom, CertificateID: ptr(2)}
	if ch := s.resolveCert(owner, nil, cache); ch.cert == nil {
		t.Fatal("owner lost its certificate")
	}
	if ch := s.resolveCert(thief, nil, cache); ch.cert != nil {
		t.Error("a cache hit served workspace 1's certificate to workspace 2")
	}
	if ch := s.resolveCert(owner, nil, cache); ch.cert == nil {
		t.Error("the foreign lookup evicted the owner's certificate")
	}
}
