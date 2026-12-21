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

// Package managedcert issues and renews certificates via ACME DNS-01; Goma still serves them as custom certs.
package managedcert

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/acme"
	"github.com/miabi-io/miabi/internal/dns"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/certificate"
	"github.com/miabi-io/miabi/internal/services/crypto"
	"github.com/miabi-io/miabi/internal/services/dnsprovider"
	"github.com/miabi-io/miabi/internal/services/quota"
	"github.com/miabi-io/miabi/internal/slug"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

var (
	ErrDomainNotFound    = errors.New("domain not found")
	ErrDomainNotVerified = errors.New("domain ownership is not verified")
	ErrNoProvider        = errors.New("domain has no connected DNS provider")
	ErrNamesUnknown      = errors.New("this certificate does not record the names it was requested for; delete it and request it again")
)

const (
	// issueOverhead bounds one issuance beyond its DNS propagation wait (ordering, validation, download).
	issueOverhead = 3 * time.Minute
	// maxPropagation caps a provider's propagation ceiling so an issuance always ends.
	maxPropagation = 15 * time.Minute
	// staleIssuing is longer than any issuance can run, so a row still issuing after it was abandoned by a restart.
	staleIssuing = maxPropagation + issueOverhead + 2*time.Minute
	// challengeTTL is the TTL of the _acme-challenge TXT records we write.
	challengeTTL = 60 * time.Second
	// waitRetry re-checks a certificate waiting on its domain; the domain hook usually issues it sooner.
	waitRetry = 15 * time.Minute
)

// Service issues + renews managed certificates.
type Service struct {
	certs        *certificate.Service
	dnsProviders *dnsprovider.Service
	domains      *repositories.DomainRepository
	accounts     *repositories.ACMEAccountRepository
	quota        *quota.Service
	email        string
	caDirURL     string
	renewWithin  time.Duration
}

func NewService(
	certs *certificate.Service,
	dnsProviders *dnsprovider.Service,
	domains *repositories.DomainRepository,
	accounts *repositories.ACMEAccountRepository,
	email, caDirURL string,
	renewWithin time.Duration,
) *Service {
	if caDirURL == "" {
		caDirURL = acme.DirectoryProduction
	}
	return &Service{
		certs: certs, dnsProviders: dnsProviders, domains: domains, accounts: accounts,
		email: email, caDirURL: caDirURL, renewWithin: renewWithin,
	}
}

func (s *Service) SetQuota(q *quota.Service) { s.quota = q }

// Request returns the "issuing" row immediately and issues in the background; callers poll its status.
func (s *Service) Request(workspaceID, domainID uint, name string, includeWildcard, autoRenew bool) (*models.Certificate, error) {
	if s.quota.Enabled() {
		if err := s.quota.Require(workspaceID, quota.CapDNSProviders); err != nil {
			return nil, err
		}
	}
	return s.request(workspaceID, domainID, name, includeWildcard, autoRenew)
}

// RequestPlatform is Request for the platform's own certificates, which no workspace plan may deny.
func (s *Service) RequestPlatform(workspaceID, domainID uint, name string) (*models.Certificate, error) {
	return s.request(workspaceID, domainID, name, true, true)
}

func (s *Service) request(workspaceID, domainID uint, name string, includeWildcard, autoRenew bool) (*models.Certificate, error) {
	d, err := s.domains.FindInWorkspace(workspaceID, domainID)
	if err != nil {
		return nil, ErrDomainNotFound
	}
	if !d.Verified {
		return nil, ErrDomainNotVerified
	}
	if d.DNSProviderID == nil {
		return nil, ErrNoProvider
	}
	names := []string{d.Name}
	if includeWildcard {
		names = append(names, "*."+d.Name)
	}
	name = slug.Make(name, slug.Make(d.Name, ""))
	cert, err := s.certs.BeginManaged(workspaceID, name, d.DNSProviderID, autoRenew, names)
	if err != nil {
		return nil, err
	}
	go s.issue(workspaceID, cert.ID, names, d.DNSProviderID)
	return cert, nil
}

// Declare converges a declared certificate; one whose domain is not ready yet waits for it instead of failing the apply.
func (s *Service) Declare(workspaceID uint, name, domain string, wildcard, autoRenew bool) (*models.Certificate, error) {
	if s.quota.Enabled() {
		if err := s.quota.Require(workspaceID, quota.CapDNSProviders); err != nil {
			return nil, err
		}
	}
	name = slug.Make(name, "")
	names := []string{domain}
	if wildcard {
		names = append(names, "*."+domain)
	}
	if c, err := s.certs.GetByName(workspaceID, name); err == nil {
		if c.Source != models.CertSourceACME {
			return nil, certificate.ErrNameTaken
		}
		if slices.Equal(namesOf(*c), names) {
			if err := s.certs.SetAutoRenew(workspaceID, c.ID, autoRenew); err != nil {
				return nil, err
			}
			return s.certs.Get(workspaceID, c.ID)
		}
	}
	d, derr := s.zoneDomain(workspaceID, domain)
	var pid *uint
	if derr == nil {
		pid = d.DNSProviderID
	}
	cert, err := s.certs.BeginManaged(workspaceID, name, pid, autoRenew, names)
	if err != nil {
		return nil, err
	}
	switch {
	case derr != nil:
	case !d.Verified:
		derr = ErrDomainNotVerified
	case d.DNSProviderID == nil:
		derr = ErrNoProvider
	default:
		go s.issue(workspaceID, cert.ID, names, d.DNSProviderID)
		return cert, nil
	}
	s.fail(workspaceID, cert.ID, derr)
	return s.certs.Get(workspaceID, cert.ID)
}

// DomainIssuable issues the workspace's failed certificates under a domain that just became verified or gained a provider.
func (s *Service) DomainIssuable(workspaceID uint, domain string) {
	certs, err := s.certs.List(workspaceID)
	if err != nil {
		return
	}
	domain = strings.ToLower(domain)
	for i := range certs {
		c := certs[i]
		if c.Source != models.CertSourceACME || c.Status != models.CertStatusFailed {
			continue
		}
		names := namesOf(c)
		if len(names) == 0 {
			continue
		}
		if z, err := s.zoneDomain(workspaceID, names[0]); err != nil || strings.ToLower(z.Name) != domain {
			continue
		}
		logger.Info("managedcert: domain ready, issuing", "cert", c.ID, "name", c.Name, "domain", domain)
		if _, err := s.reissue(workspaceID, c.ID); err != nil && !errors.Is(err, certificate.ErrIssuing) {
			s.fail(workspaceID, c.ID, err)
		}
	}
}

// Sequential since there are few.
func (s *Service) RenewDue() {
	due, err := s.certs.ListManagedDue(s.renewWithin)
	if err != nil {
		logger.Warn("managedcert: list due failed", "error", err)
		return
	}
	for i := range due {
		c := due[i]
		if c.Status == models.CertStatusIssuing {
			continue // already in flight
		}
		logger.Info("managedcert: renewing", "cert", c.ID, "name", c.Name, "not_after", c.NotAfter)
		names := namesOf(c)
		if _, err := s.certs.BeginManaged(c.WorkspaceID, c.Name, c.DNSProviderID, c.AutoRenew, names); err != nil {
			logger.Warn("managedcert: begin renew failed", "cert", c.ID, "error", err)
			continue
		}
		s.issue(c.WorkspaceID, c.ID, names, c.DNSProviderID)
	}
}

// Reissue retries a failed certificate or renews an active one now, through the domain's current DNS provider.
func (s *Service) Reissue(workspaceID, certID uint) (*models.Certificate, error) {
	if s.quota.Enabled() {
		if err := s.quota.Require(workspaceID, quota.CapDNSProviders); err != nil {
			return nil, err
		}
	}
	return s.reissue(workspaceID, certID)
}

// ReissuePlatform is Reissue for the platform's own certificates, which no workspace plan may deny.
func (s *Service) ReissuePlatform(workspaceID, certID uint) (*models.Certificate, error) {
	return s.reissue(workspaceID, certID)
}

func (s *Service) reissue(workspaceID, certID uint) (*models.Certificate, error) {
	cert, err := s.certs.Get(workspaceID, certID)
	if err != nil {
		return nil, err
	}
	if cert.Source != models.CertSourceACME {
		return nil, certificate.ErrNotManaged
	}
	names := namesOf(*cert)
	if len(names) == 0 {
		return nil, ErrNamesUnknown
	}
	d, err := s.zoneDomain(workspaceID, names[0])
	if err != nil {
		return nil, err
	}
	if !d.Verified {
		return nil, ErrDomainNotVerified
	}
	if d.DNSProviderID == nil {
		return nil, ErrNoProvider
	}
	// A process restart abandons an in-flight issuance, which would otherwise stay "issuing" forever.
	cert, err = s.certs.BeginReissue(workspaceID, certID, time.Now().Add(-staleIssuing), *d.DNSProviderID, names)
	if err != nil {
		return nil, err
	}
	go s.issue(workspaceID, cert.ID, names, d.DNSProviderID)
	return cert, nil
}

// namesOf prefers what was requested; certificates issued before that was recorded fall back to their SANs.
func namesOf(c models.Certificate) []string {
	if len(c.RequestedNames) > 0 {
		return c.RequestedNames
	}
	return c.DNSNames
}

// retrySchedule spaces automatic retries so a failing domain stays well inside the CA's limit of 5 failed validations an hour.
var retrySchedule = []time.Duration{10 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour, 24 * time.Hour}

func retryDelay(attempts int) time.Duration {
	i := min(max(attempts-1, 0), len(retrySchedule)-1)
	return retrySchedule[i]
}

// RetryFailed tries failed certificates again once their retry is due; sequential since there are few.
func (s *Service) RetryFailed() {
	due, err := s.certs.ListRetryDue(time.Now())
	if err != nil {
		logger.Warn("managedcert: list retries failed", "error", err)
		return
	}
	for i := range due {
		c := due[i]
		if !retriesItself(c) {
			continue
		}
		logger.Info("managedcert: retrying", "cert", c.ID, "name", c.Name, "attempt", c.IssueAttempts+1)
		_, err := s.reissue(c.WorkspaceID, c.ID)
		switch {
		case err == nil, errors.Is(err, certificate.ErrIssuing):
		default:
			// The cause is recorded and the next retry pushed back, so a domain that lost its provider is not retried every run.
			s.fail(c.WorkspaceID, c.ID, err)
		}
	}
}

// retriesItself is false for a renewal failure of a certificate that is not renewed automatically: that one waits for a person.
func retriesItself(c models.Certificate) bool {
	return c.AutoRenew || c.NotAfter.IsZero()
}

func (s *Service) issue(workspaceID, certID uint, names []string, providerID *uint) {
	zone, prov, propagation, err := s.resolveZoneAndProvider(workspaceID, names, providerID)
	if err != nil {
		s.fail(workspaceID, certID, err)
		return
	}
	if propagation <= 0 {
		propagation = acme.DefaultPropagation
	}
	propagation = min(propagation, maxPropagation)
	ctx, cancel := context.WithTimeout(context.Background(), propagation+issueOverhead)
	defer cancel()
	acct, err := s.account()
	if err != nil {
		s.fail(workspaceID, certID, fmt.Errorf("acme account: %w", err))
		return
	}
	solver := acme.SolverFuncs{
		Present: func(ctx context.Context, fqdn, value string) error {
			return prov.SetRecord(ctx, zone, dns.Record{Type: "TXT", Name: strings.TrimSuffix(fqdn, "."), Value: value, TTL: challengeTTL})
		},
		CleanUp: func(ctx context.Context, fqdn, value string) error {
			return prov.DeleteRecord(ctx, zone, dns.Record{Type: "TXT", Name: strings.TrimSuffix(fqdn, "."), Value: value})
		},
	}
	certPEM, keyPEM, err := acme.Obtain(ctx, s.caDirURL, acct, names, solver, propagation)
	if err != nil {
		s.fail(workspaceID, certID, err)
		return
	}
	if _, err := s.certs.CompleteManaged(workspaceID, certID, certPEM, keyPEM); err != nil {
		s.fail(workspaceID, certID, fmt.Errorf("store certificate: %w", err))
		return
	}
	logger.Info("managedcert: issued", "cert", certID, "names", names)
}

// beforeCA is a failure the CA never saw, so it spends none of the CA's failed-validation budget.
func beforeCA(err error) bool {
	return errors.Is(err, ErrDomainNotVerified) || errors.Is(err, ErrNoProvider) || errors.Is(err, ErrDomainNotFound)
}

func (s *Service) fail(workspaceID, certID uint, cause error) {
	if beforeCA(cause) {
		logger.Info("managedcert: waiting on its domain", "cert", certID, "reason", cause)
		_ = s.certs.WaitManaged(workspaceID, certID, cause.Error(), time.Now().Add(waitRetry))
		return
	}
	logger.Warn("managedcert: issuance failed", "cert", certID, "error", cause)
	retry := retryDelay
	if c, err := s.certs.Get(workspaceID, certID); err == nil && !retriesItself(*c) {
		retry = nil
	}
	_ = s.certs.FailManaged(workspaceID, certID, cause.Error(), retry)
}

func (s *Service) resolveZoneAndProvider(workspaceID uint, names []string, providerID *uint) (string, dns.Provider, time.Duration, error) {
	if len(names) == 0 {
		return "", nil, 0, ErrDomainNotFound
	}
	zone, err := s.zoneDomain(workspaceID, names[0])
	if err != nil {
		return "", nil, 0, err
	}
	pid := providerID
	if pid == nil {
		pid = zone.DNSProviderID
	}
	if pid == nil {
		return "", nil, 0, ErrNoProvider
	}
	prov, err := s.dnsProviders.Provider(workspaceID, *pid)
	if err != nil {
		return "", nil, 0, err
	}
	return zone.Name, prov, s.dnsProviders.PropagationTimeout(workspaceID, *pid), nil
}

// zoneDomain is the workspace's most specific domain holding name.
func (s *Service) zoneDomain(workspaceID uint, name string) (*models.Domain, error) {
	base := strings.ToLower(strings.TrimPrefix(name, "*."))
	doms, err := s.domains.ListByWorkspace(workspaceID)
	if err != nil {
		return nil, err
	}
	var zone *models.Domain
	for i := range doms {
		n := strings.ToLower(doms[i].Name)
		if base == n || strings.HasSuffix(base, "."+n) {
			if zone == nil || len(n) > len(zone.Name) {
				zone = &doms[i]
			}
		}
	}
	if zone == nil {
		return nil, ErrDomainNotFound
	}
	return zone, nil
}

// The account key is encrypted at rest.
func (s *Service) account() (*acme.Account, error) {
	if a, err := s.accounts.FindByCA(s.caDirURL); err == nil {
		keyPEM, derr := crypto.Decrypt(a.KeyEnc)
		if derr != nil {
			return nil, derr
		}
		key, kerr := acme.DecodeKey(keyPEM)
		if kerr != nil {
			return nil, kerr
		}
		reg, rerr := acme.DecodeRegistration(a.RegistrationJSON)
		if rerr != nil {
			return nil, rerr
		}
		return &acme.Account{Email: a.Email, Key: key, Registration: reg}, nil
	}
	// First use: generate a key, register with the CA, and persist.
	key, err := acme.GenerateAccountKey()
	if err != nil {
		return nil, err
	}
	reg, err := acme.Register(s.caDirURL, s.email, key)
	if err != nil {
		return nil, err
	}
	keyPEM, err := acme.EncodeKey(key)
	if err != nil {
		return nil, err
	}
	keyEnc, err := crypto.Encrypt(keyPEM)
	if err != nil {
		return nil, err
	}
	regJSON, _ := acme.EncodeRegistration(reg)
	if cerr := s.accounts.Create(&models.ACMEAccount{
		CADirURL: s.caDirURL, Email: s.email, KeyEnc: keyEnc, RegistrationJSON: regJSON,
	}); cerr != nil {
		logger.Warn("managedcert: persist acme account failed", "error", cerr)
	}
	return &acme.Account{Email: s.email, Key: key, Registration: reg}, nil
}
