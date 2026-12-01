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

package billing

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/dnsprovider"
)

// SettingExternalDomain is the external domain the console last pushed.
const SettingExternalDomain = "billing.external_domain"

// externalRetryAfter keeps a failing issuance from hitting the CA's failed-validation limit.
const externalRetryAfter = time.Hour

var (
	ErrExternalUnavailable   = coded(http.StatusServiceUnavailable, "BILLING_EXTERNAL_DOMAIN_UNAVAILABLE", "the external domain cannot be managed on this instance")
	ErrExternalNotConfigured = coded(http.StatusNotFound, "BILLING_EXTERNAL_DOMAIN_NOT_CONFIGURED", "the console has not set an external domain")
	ErrExternalInvalid       = coded(http.StatusBadRequest, "BILLING_INVALID_REQUEST", "domain must be a lower-case DNS name such as fra1.miabi.app")
	ErrExternalToken         = coded(http.StatusBadRequest, "BILLING_INVALID_REQUEST", "dns_api_token is required for the first push")
	ErrExternalPinned        = coded(http.StatusConflict, "BILLING_EXTERNAL_DOMAIN_PINNED", "MIABI_EXTERNAL_BASE_DOMAIN sets the external domain on this instance")
	ErrExternalTaken         = coded(http.StatusConflict, "BILLING_EXTERNAL_DOMAIN_TAKEN", "another cluster already uses this external domain")
	ErrExternalIssuing       = coded(http.StatusConflict, "BILLING_EXTERNAL_CERTIFICATE_ISSUING", "the certificate is already being issued; check again in a few minutes")
	ErrExternalUnverified    = coded(http.StatusConflict, "BILLING_EXTERNAL_DOMAIN_UNVERIFIED", "the external domain is not verified yet, so no certificate can be issued")
)

// The wiring maps the cluster service's refusals to these, so this package does not import it.
var (
	ErrClusterExternalPinned = errors.New("external domain pinned")
	ErrClusterExternalTaken  = errors.New("external domain taken")
	ErrCertificateIssuing    = errors.New("certificate issuing")
)

// ExternalDeps is what managing the default cluster's external domain needs.
type ExternalDeps struct {
	SystemWorkspace func() (uint, error)
	Cluster         func() (*models.Cluster, error)
	// SetDomain changes the default cluster's external domain and drops a certificate that no longer covers it.
	SetDomain      func(domain string) error
	SetCertificate func(certID uint) error
	Domains        ExternalDomains
	Certificates   ExternalCertificates
}

// ExternalDomains is the domain service, limited to what the external domain needs.
type ExternalDomains interface {
	FindByName(workspaceID uint, name string) (*models.Domain, error)
	Create(workspaceID uint, name string) (*models.Domain, error)
	ConnectToProvider(workspaceID uint, p *models.DNSProvider) (int, error)
	Verify(ctx context.Context, workspaceID, id uint) (*models.Domain, error)
}

// ExternalCertificates finds and requests the managed wildcard certificate.
type ExternalCertificates interface {
	FindByName(workspaceID uint, name string) (*models.Certificate, error)
	Request(workspaceID, domainID uint, name string) (*models.Certificate, error)
	// Reissue retries or renews now; it returns ErrCertificateIssuing while an attempt runs.
	Reissue(workspaceID, certID uint) (*models.Certificate, error)
}

// SetExternal wires the console-managed external domain.
func (s *Service) SetExternal(d ExternalDeps) { s.external = &d }

// ExternalDomainPush is PUT /billing/platform/external-domain.
type ExternalDomainPush struct {
	Domain string `json:"domain"`
	// DNSAPIToken may be omitted after the first push when only the domain changes.
	DNSAPIToken string `json:"dns_api_token"`
}

// ExternalDomainView reports the console-managed external domain.
type ExternalDomainView struct {
	Domain        string                   `json:"domain"`
	ClusterDomain string                   `json:"cluster_domain"`
	DNSStatus     string                   `json:"dns_status"`
	DNSError      string                   `json:"dns_error"`
	Verified      bool                     `json:"verified"`
	Certificate   *ExternalCertificateView `json:"certificate"`
}

// ExternalCertificateView is the wildcard certificate of the external domain.
type ExternalCertificateView struct {
	Name     string     `json:"name"`
	Status   string     `json:"status"`
	Error    string     `json:"error"`
	NotAfter *time.Time `json:"not_after"`
	Serving  bool       `json:"serving"`
}

// externalCertName is the managed certificate's fixed name, so a reissue reuses its row.
func externalCertName(domain string) string {
	n := "external-" + strings.ReplaceAll(domain, ".", "-")
	if len(n) > 63 {
		n = strings.TrimRight(n[:63], "-")
	}
	return n
}

func (s *Service) PushExternalDomain(ctx context.Context, in ExternalDomainPush) (*ExternalDomainView, error) {
	if s.external == nil || s.dns == nil {
		return nil, ErrExternalUnavailable
	}
	zones, err := normalizeZones([]string{in.Domain})
	if err != nil {
		return nil, ErrExternalInvalid
	}
	domain := zones[0]
	conn, err := s.Connection()
	if err != nil {
		return nil, err
	}
	if !conn.Connected {
		return nil, ErrNotConnected
	}
	ws, err := s.external.SystemWorkspace()
	if err != nil {
		return nil, err
	}
	p, err := s.dns.UpsertConsole(ctx, ws, dnsprovider.ConsoleInput{
		ServerURL: strings.TrimRight(conn.ConsoleURL, "/") + ConsoleDNSAPIPath, APIToken: in.DNSAPIToken, Zones: zones,
	})
	switch {
	case errors.Is(err, dnsprovider.ErrConsoleNameTaken):
		return nil, ErrDNSNameTaken
	case errors.Is(err, dnsprovider.ErrInvalidCredentials):
		return nil, ErrExternalToken
	case err != nil:
		return nil, err
	}
	switch err := s.external.SetDomain(domain); {
	case errors.Is(err, ErrClusterExternalPinned):
		return nil, ErrExternalPinned
	case errors.Is(err, ErrClusterExternalTaken):
		return nil, ErrExternalTaken
	case err != nil:
		return nil, err
	}
	d, err := s.external.Domains.FindByName(ws, domain)
	if err != nil {
		return nil, err
	}
	if d == nil {
		if _, err := s.external.Domains.Create(ws, domain); err != nil {
			return nil, err
		}
	} else if _, err := s.external.Domains.ConnectToProvider(ws, p); err != nil {
		return nil, err
	}
	if err := s.settings.BulkUpsert([]models.Setting{{Key: SettingExternalDomain, Value: domain, Type: models.SettingTypeString}}); err != nil {
		return nil, err
	}
	s.background(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		if err := s.ReconcileExternal(ctx); err != nil {
			logger.Warn("billing: external domain", "domain", domain, "error", err)
		}
	})
	return s.externalView(ws, domain)
}

// ExternalDomain reports the console-managed external domain.
func (s *Service) ExternalDomain() (*ExternalDomainView, error) {
	if s.external == nil {
		return nil, ErrExternalUnavailable
	}
	domain := s.externalDomain()
	if domain == "" {
		return nil, ErrExternalNotConfigured
	}
	ws, err := s.external.SystemWorkspace()
	if err != nil {
		return nil, err
	}
	return s.externalView(ws, domain)
}

func (s *Service) externalDomain() string {
	st, err := s.settings.Get(SettingExternalDomain)
	if err != nil {
		return ""
	}
	return st.Value
}

func (s *Service) externalView(ws uint, domain string) (*ExternalDomainView, error) {
	v := &ExternalDomainView{Domain: domain}
	c, err := s.external.Cluster()
	if err != nil {
		return nil, err
	}
	v.ClusterDomain = c.ExternalBaseDomain
	if p, err := s.dns.ConsoleProvider(ws); err == nil && p != nil {
		v.DNSStatus, v.DNSError = p.Status, p.LastError
	}
	if d, err := s.external.Domains.FindByName(ws, domain); err == nil && d != nil {
		v.Verified = d.Verified
	}
	cert, err := s.external.Certificates.FindByName(ws, externalCertName(domain))
	if err == nil && cert != nil {
		cv := &ExternalCertificateView{Name: cert.Name, Status: cert.Status, Error: cert.LastError,
			Serving: c.ExternalCertificateID != nil && *c.ExternalCertificateID == cert.ID && c.ExternalBaseDomain == domain}
		if !cert.NotAfter.IsZero() {
			na := cert.NotAfter
			cv.NotAfter = &na
		}
		v.Certificate = cv
	}
	return v, nil
}

// ReconcileExternal verifies the external domain, requests its wildcard certificate and serves it once active.
func (s *Service) ReconcileExternal(ctx context.Context) error {
	if s.external == nil {
		return nil
	}
	if !s.externalMu.TryLock() {
		return nil
	}
	defer s.externalMu.Unlock()
	domain := s.externalDomain()
	if domain == "" {
		return nil
	}
	ws, err := s.external.SystemWorkspace()
	if err != nil {
		return err
	}
	d, err := s.external.Domains.FindByName(ws, domain)
	if err != nil || d == nil {
		return err
	}
	if !d.Verified {
		if d, err = s.external.Domains.Verify(ctx, ws, d.ID); err != nil {
			return err
		}
	}
	name := externalCertName(domain)
	cert, err := s.external.Certificates.FindByName(ws, name)
	if err != nil {
		return err
	}
	now := s.now()
	switch {
	case cert == nil, cert.Status == models.CertStatusFailed && now.Sub(cert.UpdatedAt) >= externalRetryAfter:
		_, err := s.external.Certificates.Request(ws, d.ID, name)
		return err
	case cert.Status != models.CertStatusActive || !now.Before(cert.NotAfter):
		return nil
	}
	c, err := s.external.Cluster()
	if err != nil {
		return err
	}
	if c.ExternalBaseDomain != domain || (c.ExternalCertificateID != nil && *c.ExternalCertificateID == cert.ID) {
		return nil
	}
	return s.external.SetCertificate(cert.ID)
}

// ReissueExternalCertificate retries or renews the external domain's wildcard certificate now, skipping the retry delay.
func (s *Service) ReissueExternalCertificate(ctx context.Context) (*ExternalDomainView, error) {
	if s.external == nil {
		return nil, ErrExternalUnavailable
	}
	domain := s.externalDomain()
	if domain == "" {
		return nil, ErrExternalNotConfigured
	}
	if !s.externalMu.TryLock() {
		return nil, ErrExternalIssuing
	}
	defer s.externalMu.Unlock()
	ws, err := s.external.SystemWorkspace()
	if err != nil {
		return nil, err
	}
	d, err := s.external.Domains.FindByName(ws, domain)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, ErrExternalUnverified
	}
	if !d.Verified {
		if d, err = s.external.Domains.Verify(ctx, ws, d.ID); err != nil || !d.Verified {
			return nil, ErrExternalUnverified
		}
	}
	name := externalCertName(domain)
	cert, err := s.external.Certificates.FindByName(ws, name)
	if err != nil {
		return nil, err
	}
	if cert == nil {
		_, err = s.external.Certificates.Request(ws, d.ID, name)
	} else {
		_, err = s.external.Certificates.Reissue(ws, cert.ID)
	}
	if errors.Is(err, ErrCertificateIssuing) {
		return nil, ErrExternalIssuing
	}
	if err != nil {
		return nil, err
	}
	return s.externalView(ws, domain)
}

// externalState guards ReconcileExternal: the push and the cron must not request the same certificate twice.
type externalState struct {
	external   *ExternalDeps
	externalMu sync.Mutex
	// async runs the push's follow-up; nil starts a goroutine.
	async func(func())
}

func (s *externalState) background(f func()) {
	if s.async != nil {
		s.async(f)
		return
	}
	go f()
}
