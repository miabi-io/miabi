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
	"fmt"
	"strings"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/proxy"
)

// Where a route's certificate comes from.
const (
	CertFromRoute  = "route"
	CertFromDomain = "domain"
)

type certChoice struct {
	cert   *models.Certificate
	source string
	domain string
	// note says why a domain certificate was not inherited.
	note string
}

type cachedCert struct {
	cert     *models.Certificate
	pair     proxy.CertPair
	resolved bool
	pairOK   bool
}

// certCache is per sync; keyed by workspace too because one gateway bundle renders many workspaces.
type certCache map[certKey]*cachedCert

type certKey struct{ workspaceID, id uint }

func (s *Service) loadCert(workspaceID, id uint, cache certCache) *models.Certificate {
	if c, ok := cache[certKey{workspaceID, id}]; ok {
		return c.cert
	}
	c := &cachedCert{}
	if s.certs != nil {
		if cert, err := s.certs.Get(workspaceID, id); err == nil && cert.WorkspaceID == workspaceID {
			c.cert = cert
		}
	}
	cache[certKey{workspaceID, id}] = c
	return c.cert
}

func (s *Service) pairOf(workspaceID, id uint, cache certCache) (proxy.CertPair, bool) {
	key := certKey{workspaceID, id}
	c := cache[key]
	if c == nil {
		s.loadCert(workspaceID, id, cache)
		c = cache[key]
	}
	if !c.resolved {
		c.resolved = true
		if s.certs != nil {
			if cert, key, err := s.certs.Resolve(workspaceID, id); err == nil && cert != "" {
				c.pair, c.pairOK = proxy.CertPair{CertPEM: cert, KeyPEM: key}, true
			}
		}
	}
	return c.pair, c.pairOK
}

// resolveCert is first match wins: TLS off, the route's own certificate, an explicit provider, a generated route, the domain's certificate, else gateway ACME.
func (s *Service) resolveCert(rt *models.Route, domains []models.Domain, cache certCache) certChoice {
	switch {
	case rt.TLSMode == models.RouteTLSNone:
		return certChoice{}
	case rt.TLSMode == models.RouteTLSCustom:
		if rt.CertificateID == nil {
			return certChoice{}
		}
		return certChoice{cert: s.loadCert(rt.WorkspaceID, *rt.CertificateID, cache), source: CertFromRoute}
	case strings.TrimSpace(rt.TLSProvider) != "", rt.Generated:
		return certChoice{}
	}
	return s.domainCert(rt, domains, cache)
}

// All or nothing, because the gateway takes one certificate per route.
func (s *Service) domainCert(rt *models.Route, domains []models.Domain, cache certCache) certChoice {
	var certID *uint
	var from string
	inherits, plain := false, false
	for _, h := range rt.Hosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" {
			continue
		}
		d := matchDomain(h, domains)
		if d == nil || d.CertificateID == nil {
			plain = true
			continue
		}
		if inherits && *certID != *d.CertificateID {
			return certChoice{note: "its hosts are under domains with different certificates, so it serves a gateway ACME certificate"}
		}
		certID, from, inherits = d.CertificateID, d.Name, true
	}
	if !inherits {
		return certChoice{}
	}
	if plain {
		return certChoice{note: "some of its hosts are under a domain without a certificate, so it serves a gateway ACME certificate"}
	}
	cert := s.loadCert(rt.WorkspaceID, *certID, cache)
	if cert == nil {
		return certChoice{}
	}
	if strings.TrimSpace(cert.CertPEM) == "" {
		return certChoice{note: fmt.Sprintf("certificate %s from domain %s is not issued yet, so it serves a gateway ACME certificate", cert.Name, from)}
	}
	for _, h := range rt.Hosts {
		if strings.TrimSpace(h) != "" && !cert.Covers(h) {
			return certChoice{note: fmt.Sprintf("certificate %s from domain %s does not cover %s, so it serves a gateway ACME certificate", cert.Name, from, strings.ToLower(strings.TrimSpace(h)))}
		}
	}
	return certChoice{cert: cert, source: CertFromDomain, domain: from}
}

// applyServedCert attaches the chosen certificate to a route the gateway serves, or the generated-URL one.
func (s *Service) applyServedCert(rr *proxy.RenderedRoute, rt *models.Route, app *models.Application, domains []models.Domain, cache certCache, ext map[uint]externalCert) {
	ch := s.resolveCert(rt, domains, cache)
	if ch.cert != nil {
		if pair, ok := s.pairOf(rt.WorkspaceID, ch.cert.ID, cache); ok {
			rr.Certs = []proxy.CertPair{pair}
			if ch.source == CertFromDomain {
				rr.TLSProvider = ""
			}
			return
		}
	}
	s.withExternalCert(rr, rt, app, ext)
}

func (s *Service) annotateCert(rt *models.Route, domains []models.Domain) {
	ch := s.resolveCert(rt, domains, certCache{})
	rt.CertificateSource, rt.CertificateNote, rt.CertificateDomain = ch.source, ch.note, ch.domain
	rt.EffectiveCertificateID, rt.EffectiveCertificateName = nil, ""
	if ch.cert != nil {
		id := ch.cert.ID
		rt.EffectiveCertificateID, rt.EffectiveCertificateName = &id, ch.cert.Name
	}
}
