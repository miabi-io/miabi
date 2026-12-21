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

// Package certificate manages imported TLS certificates; ACME is handled by Goma.
package certificate

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/crypto"
	"github.com/miabi-io/miabi/internal/services/quota"
	"github.com/miabi-io/miabi/internal/slug"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

var (
	ErrNotFound     = errors.New("certificate not found")
	ErrNameRequired = errors.New("certificate name is required")
	ErrNameTaken    = errors.New("a certificate with this name already exists")
	ErrPEMRequired  = errors.New("a certificate and private key are required")
	ErrInvalidPEM   = errors.New("invalid certificate or key (the key must match the certificate)")
	ErrInUse        = errors.New("certificate is referenced by one or more routes or domains; detach them first")
	// A custom cert must be tied to a domain the workspace controls.
	ErrNoDomains = errors.New("add a domain to this workspace before importing a certificate")
	// Prevents importing a cert for hosts the workspace does not control.
	ErrDomainMismatch = errors.New("certificate name is not covered by a registered domain")
	// Registering proves nothing, and a cert for someone else's name takes that hostname's TLS.
	ErrDomainUnverified = errors.New("certificate name needs a verified domain")
	// ErrDomainBanned refuses a certificate under a domain an admin has banned.
	ErrDomainBanned = errors.New("certificate name is under a banned domain")
	// ErrServesExternalAccess refuses deleting a certificate a cluster serves its generated URLs from.
	ErrNotManaged           = errors.New("only a certificate issued through a DNS provider can be reissued")
	ErrIssuing              = errors.New("this certificate is already being issued; wait for the attempt to finish")
	ErrServesExternalAccess = errors.New("certificate serves generated app URLs; choose another certificate for the location first")
)

// SystemWorkspace finds the platform's system workspace, whose certificates may serve generated app URLs.
type SystemWorkspace interface {
	FindSystem() (*models.Workspace, error)
}

type RouteRefs interface {
	RoutesUsingCertificate(workspaceID, certID uint) ([]models.Route, error)
}

type DomainRefs interface {
	ListByCertificate(workspaceID, certID uint) ([]models.Domain, error)
}

// nil disables the domain checks.
type DomainLister interface {
	ListByWorkspace(workspaceID uint) ([]models.Domain, error)
}

// WorkspacePrivilege reports whether a workspace holds the platform-admin-granted privileged flag.
type WorkspacePrivilege interface {
	FindByID(id uint) (*models.Workspace, error)
}

type Service struct {
	repo        *repositories.CertificateRepository
	routes      RouteRefs
	domainRefs  DomainRefs
	domains     DomainLister
	workspaces  WorkspacePrivilege
	quota       *quota.Service
	system      SystemWorkspace
	clusterRefs func(certID uint) ([]string, error)
	onChange    func(*models.Certificate)
}

func NewService(repo *repositories.CertificateRepository) *Service {
	return &Service{repo: repo}
}

// SetRouteRefs wires the route-usage lookup used for the delete guard and usage.
func (s *Service) SetRouteRefs(r RouteRefs) { s.routes = r }

// SetDomainRefs wires the domain-usage lookup used for the delete guard and usage.
func (s *Service) SetDomainRefs(d DomainRefs) { s.domainRefs = d }

// SetDomains wires the registered-domain lister used to gate certificate imports.
func (s *Service) SetDomains(d DomainLister) { s.domains = d }

// SetWorkspacePrivilege wires the privileged-workspace check that mirrors the route serve gate.
func (s *Service) SetWorkspacePrivilege(w WorkspacePrivilege) { s.workspaces = w }

// SetQuota wires the plan/quota enforcer (nil-safe; gates the custom-TLS capability).
func (s *Service) SetQuota(q *quota.Service) { s.quota = q }

// SetSystemWorkspace wires the lookup behind SystemCertificate and ResolveSystem.
func (s *Service) SetSystemWorkspace(w SystemWorkspace) { s.system = w }

// SetClusterRefs wires the delete guard for certificates serving a cluster's generated URLs.
func (s *Service) SetClusterRefs(fn func(certID uint) ([]string, error)) { s.clusterRefs = fn }

// SetOnChange wires a callback run after a certificate is replaced or renewed.
func (s *Service) SetOnChange(fn func(*models.Certificate)) { s.onChange = fn }

func (s *Service) changed(c *models.Certificate) {
	if s.onChange != nil {
		s.onChange(c)
	}
}

func (s *Service) systemID() (uint, error) {
	if s.system == nil {
		return 0, ErrNotFound
	}
	ws, err := s.system.FindSystem()
	if err != nil {
		return 0, ErrNotFound
	}
	return ws.ID, nil
}

// SystemCertificate returns a certificate kept in the system workspace.
func (s *Service) SystemCertificate(id uint) (*models.Certificate, error) {
	wsID, err := s.systemID()
	if err != nil {
		return nil, err
	}
	return s.Get(wsID, id)
}

// ListSystem returns the system workspace's certificates.
func (s *Service) ListSystem() ([]models.Certificate, error) {
	wsID, err := s.systemID()
	if err != nil {
		return nil, err
	}
	return s.List(wsID)
}

// ResolveSystem returns a system-workspace certificate's PEM and decrypted key.
func (s *Service) ResolveSystem(id uint) (certPEM, keyPEM string, err error) {
	wsID, err := s.systemID()
	if err != nil {
		return "", "", err
	}
	return s.Resolve(wsID, id)
}

func (s *Service) List(workspaceID uint) ([]models.Certificate, error) {
	return s.repo.ListByWorkspace(workspaceID)
}

func (s *Service) Get(workspaceID, id uint) (*models.Certificate, error) {
	c, err := s.repo.FindInWorkspace(workspaceID, id)
	if err != nil {
		return nil, ErrNotFound
	}
	return c, nil
}

func (s *Service) GetByName(workspaceID uint, name string) (*models.Certificate, error) {
	c, err := s.repo.FindByName(workspaceID, name)
	if err != nil {
		return nil, ErrNotFound
	}
	return c, nil
}

// SetMetadata stamps the ownership labels a declarative prune is scoped by.
func (s *Service) SetMetadata(workspaceID, id uint, md models.Metadata) error {
	c, err := s.repo.FindInWorkspace(workspaceID, id)
	if err != nil {
		return ErrNotFound
	}
	c.Metadata = md
	return s.repo.Update(c)
}

// SetAutoRenew flips renewal without re-issuing.
func (s *Service) SetAutoRenew(workspaceID, id uint, on bool) error {
	c, err := s.repo.FindInWorkspace(workspaceID, id)
	if err != nil {
		return ErrNotFound
	}
	if c.AutoRenew == on {
		return nil
	}
	c.AutoRenew = on
	return s.repo.Update(c)
}

// displayName falls back to the raw name when blank.
func (s *Service) Import(workspaceID uint, name, displayName, certPEM, keyPEM string) (*models.Certificate, error) {
	if err := s.quota.Require(workspaceID, quota.CapCustomTLS); err != nil {
		return nil, err
	}
	handle := slug.Make(name, "")
	if handle == "" {
		return nil, ErrNameRequired
	}
	label := strings.TrimSpace(displayName)
	if label == "" {
		label = strings.TrimSpace(name)
	}
	taken, err := s.repo.ExistsByName(workspaceID, handle)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, ErrNameTaken
	}
	meta, err := parse(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	if err := s.validateAgainstDomains(workspaceID, meta); err != nil {
		return nil, err
	}
	keyEnc, err := crypto.EncryptWS(workspaceID, keyPEM)
	if err != nil {
		return nil, err
	}
	cert := &models.Certificate{
		WorkspaceID: workspaceID, Name: handle, DisplayName: label,
		CertPEM: strings.TrimSpace(certPEM), KeyEnc: keyEnc,
	}
	meta.apply(cert)
	if err := s.repo.Create(cert); err != nil {
		return nil, err
	}
	return cert, nil
}

// Rotate is Replace gated like Import, for the declarative path where a rotation is just another write.
func (s *Service) Rotate(workspaceID, id uint, certPEM, keyPEM string) (*models.Certificate, error) {
	if err := s.quota.Require(workspaceID, quota.CapCustomTLS); err != nil {
		return nil, err
	}
	return s.Replace(workspaceID, id, "", certPEM, keyPEM)
}

// A blank name keeps the current name.
func (s *Service) Replace(workspaceID, id uint, name, certPEM, keyPEM string) (*models.Certificate, error) {
	cert, err := s.repo.FindInWorkspace(workspaceID, id)
	if err != nil {
		return nil, ErrNotFound
	}
	meta, err := parse(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	if err := s.validateAgainstDomains(workspaceID, meta); err != nil {
		return nil, err
	}
	keyEnc, err := crypto.EncryptWS(workspaceID, keyPEM)
	if err != nil {
		return nil, err
	}
	if n := slug.Make(name, ""); n != "" && n != cert.Name {
		taken, err := s.repo.ExistsByName(workspaceID, n)
		if err != nil {
			return nil, err
		}
		if taken {
			return nil, ErrNameTaken
		}
		cert.Name = n
	}
	cert.CertPEM = strings.TrimSpace(certPEM)
	cert.KeyEnc = keyEnc
	meta.apply(cert)
	if err := s.repo.Update(cert); err != nil {
		return nil, err
	}
	s.changed(cert)
	return cert, nil
}

// Refuses to overwrite an imported cert; a nil provider records a certificate that waits for its domain to gain one.
func (s *Service) BeginManaged(workspaceID uint, name string, dnsProviderID *uint, autoRenew bool, names []string) (*models.Certificate, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrNameRequired
	}
	var pid *uint
	if dnsProviderID != nil {
		v := *dnsProviderID
		pid = &v
	}
	if existing, err := s.repo.FindByName(workspaceID, name); err == nil {
		if existing.Source != models.CertSourceACME {
			return nil, ErrNameTaken // don't clobber an imported cert
		}
		existing.Status = models.CertStatusIssuing
		existing.LastError = ""
		existing.DNSProviderID = pid
		existing.AutoRenew = autoRenew
		existing.RequestedNames = names
		existing.IssueAttempts, existing.NextRetryAt = 0, nil
		if err := s.repo.Update(existing); err != nil {
			return nil, err
		}
		return existing, nil
	}
	cert := &models.Certificate{
		WorkspaceID: workspaceID, Name: name,
		Source: models.CertSourceACME, Status: models.CertStatusIssuing,
		DNSProviderID: pid, AutoRenew: autoRenew, RequestedNames: names,
	}
	if err := s.repo.Create(cert); err != nil {
		return nil, err
	}
	return cert, nil
}

// CompleteManaged stores an issued cert/key on a managed row and marks it active.
func (s *Service) CompleteManaged(workspaceID, id uint, certPEM, keyPEM string) (*models.Certificate, error) {
	cert, err := s.repo.FindInWorkspace(workspaceID, id)
	if err != nil {
		return nil, ErrNotFound
	}
	meta, err := parse(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	keyEnc, err := crypto.EncryptWS(workspaceID, keyPEM)
	if err != nil {
		return nil, err
	}
	cert.CertPEM = strings.TrimSpace(certPEM)
	cert.KeyEnc = keyEnc
	cert.Source = models.CertSourceACME
	cert.Status = models.CertStatusActive
	cert.LastError = ""
	cert.IssueAttempts, cert.NextRetryAt = 0, nil
	meta.apply(cert)
	if err := s.repo.Update(cert); err != nil {
		return nil, err
	}
	s.changed(cert)
	return cert, nil
}

// FailManaged marks a managed row failed with the cause (kept for the UI) and schedules its next automatic attempt.
func (s *Service) FailManaged(workspaceID, id uint, cause string, retryIn func(attempts int) time.Duration) error {
	cert, err := s.repo.FindInWorkspace(workspaceID, id)
	if err != nil {
		return ErrNotFound
	}
	cert.Status = models.CertStatusFailed
	cert.LastError = cause
	cert.IssueAttempts++
	cert.NextRetryAt = nil
	if retryIn != nil {
		at := time.Now().Add(retryIn(cert.IssueAttempts))
		cert.NextRetryAt = &at
	}
	return s.repo.Update(cert)
}

// WaitManaged marks a managed row failed for a cause outside the CA, so it neither counts as an attempt nor backs off.
func (s *Service) WaitManaged(workspaceID, id uint, cause string, retryAt time.Time) error {
	cert, err := s.repo.FindInWorkspace(workspaceID, id)
	if err != nil {
		return ErrNotFound
	}
	cert.Status = models.CertStatusFailed
	cert.LastError = cause
	cert.NextRetryAt = &retryAt
	return s.repo.Update(cert)
}

// BeginReissue claims a managed certificate for a new issuance; an attempt older than staleBefore counts as abandoned.
func (s *Service) BeginReissue(workspaceID, id uint, staleBefore time.Time, dnsProviderID uint, names []string) (*models.Certificate, error) {
	cert, err := s.repo.FindInWorkspace(workspaceID, id)
	if err != nil {
		return nil, ErrNotFound
	}
	if cert.Source != models.CertSourceACME {
		return nil, ErrNotManaged
	}
	ok, err := s.repo.ClaimReissue(workspaceID, id, staleBefore)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrIssuing
	}
	cert.Status, cert.LastError = models.CertStatusIssuing, ""
	cert.DNSProviderID, cert.RequestedNames = &dnsProviderID, names
	if err := s.repo.Update(cert); err != nil {
		return nil, err
	}
	return cert, nil
}

// ListRetryDue returns failed managed certificates whose automatic retry is due.
func (s *Service) ListRetryDue(now time.Time) ([]models.Certificate, error) {
	return s.repo.ListRetryDue(now)
}

// ListManagedDue returns ACME auto-renew certificates within `within` of expiry.
func (s *Service) ListManagedDue(within time.Duration) ([]models.Certificate, error) {
	return s.repo.ListManagedExpiring(time.Now().Add(within))
}

// Delete removes a certificate, refusing while any route references it.
func (s *Service) Delete(workspaceID, id uint) error {
	cert, err := s.repo.FindInWorkspace(workspaceID, id)
	if err != nil {
		return ErrNotFound
	}
	if used, err := s.Usage(workspaceID, id); err != nil {
		return err
	} else if len(used) > 0 {
		return ErrInUse
	}
	if used, err := s.UsageDomains(workspaceID, id); err != nil {
		return err
	} else if len(used) > 0 {
		return ErrInUse
	}
	if s.clusterRefs != nil {
		names, err := s.clusterRefs(cert.ID)
		if err != nil {
			return err
		}
		if len(names) > 0 {
			return fmt.Errorf("%w: %s", ErrServesExternalAccess, strings.Join(names, ", "))
		}
	}
	return s.repo.Delete(cert.ID)
}

// Usage returns the routes referencing a certificate.
func (s *Service) Usage(workspaceID, id uint) ([]models.Route, error) {
	if s.routes == nil {
		return nil, nil
	}
	return s.routes.RoutesUsingCertificate(workspaceID, id)
}

// UsageDomains returns the domains serving a certificate to their routes.
func (s *Service) UsageDomains(workspaceID, id uint) ([]models.Domain, error) {
	if s.domainRefs == nil {
		return nil, nil
	}
	return s.domainRefs.ListByCertificate(workspaceID, id)
}

func (s *Service) MatchHost(workspaceID uint, host string) ([]models.Certificate, error) {
	all, err := s.repo.ListByWorkspace(workspaceID)
	if err != nil {
		return nil, err
	}
	host = strings.ToLower(strings.TrimSpace(host))
	out := make([]models.Certificate, 0)
	for i := range all {
		if all[i].Covers(host) {
			out = append(out, all[i])
		}
	}
	return out, nil
}

const expiryHorizon = 30 * 24 * time.Hour

func (s *Service) CheckExpiry() (int, error) {
	now := time.Now()
	certs, err := s.repo.ListExpiringBefore(now.Add(expiryHorizon))
	if err != nil {
		return 0, err
	}
	for i := range certs {
		days := int(certs[i].NotAfter.Sub(now).Hours() / 24)
		logger.Warn("TLS certificate expiring soon",
			"name", certs[i].Name, "workspace", certs[i].WorkspaceID,
			"days_left", days, "not_after", certs[i].NotAfter.Format(time.RFC3339))
	}
	return len(certs), nil
}

// Resolve returns a certificate's PEM and decrypted key for proxy rendering.
func (s *Service) Resolve(workspaceID, id uint) (certPEM, keyPEM string, err error) {
	cert, err := s.repo.FindInWorkspace(workspaceID, id)
	if err != nil {
		return "", "", ErrNotFound
	}
	key, err := crypto.Decrypt(cert.KeyEnc)
	if err != nil {
		return "", "", err
	}
	return cert.CertPEM, key, nil
}

type certMeta struct {
	commonName string
	dnsNames   []string
	issuer     string
	notBefore  time.Time
	notAfter   time.Time
	serialHex  string
}

func (m *certMeta) apply(c *models.Certificate) {
	c.CommonName = m.commonName
	c.DNSNames = m.dnsNames
	c.Issuer = m.issuer
	c.NotBefore = m.notBefore
	c.NotAfter = m.notAfter
	c.SerialHex = m.serialHex
}

func parse(certPEM, keyPEM string) (*certMeta, error) {
	if strings.TrimSpace(certPEM) == "" || strings.TrimSpace(keyPEM) == "" {
		return nil, ErrPEMRequired
	}
	pair, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPEM, err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPEM, err)
	}
	names := leaf.DNSNames
	if len(names) == 0 && leaf.Subject.CommonName != "" {
		names = []string{leaf.Subject.CommonName}
	}
	return &certMeta{
		commonName: leaf.Subject.CommonName,
		dnsNames:   names,
		issuer:     leaf.Issuer.String(),
		notBefore:  leaf.NotBefore,
		notAfter:   leaf.NotAfter,
		serialHex:  leaf.SerialNumber.Text(16),
	}, nil
}

// A nil domain lister skips the checks.
func (s *Service) validateAgainstDomains(workspaceID uint, meta *certMeta) error {
	if s.domains == nil {
		return nil
	}
	domains, err := s.domains.ListByWorkspace(workspaceID)
	if err != nil {
		return err
	}
	if len(domains) == 0 {
		return ErrNoDomains
	}
	// Collect the cert's asserted names (CN + SANs), normalized and de-duplicated.
	seen := map[string]bool{}
	names := make([]string, 0, len(meta.dnsNames)+1)
	for _, n := range append([]string{meta.commonName}, meta.dnsNames...) {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		names = append(names, n)
	}

	privileged := s.privileged(workspaceID)
	for _, n := range names {
		d := coveringDomain(n, domains)
		switch {
		case d == nil:
			return fmt.Errorf("%w: %s", ErrDomainMismatch, n)
		case d.Banned:
			return fmt.Errorf("%w: %s", ErrDomainBanned, n)
		case !d.Verified && !privileged:
			return fmt.Errorf("%w: %s", ErrDomainUnverified, n)
		}
	}
	return nil
}

// Unwired or unreadable means not privileged.
func (s *Service) privileged(workspaceID uint) bool {
	if s.workspaces == nil {
		return false
	}
	ws, err := s.workspaces.FindByID(workspaceID)
	return err == nil && ws.Privileged
}

// Returns the domain itself so the caller can check it is verified and unbanned.
func coveringDomain(name string, domains []models.Domain) *models.Domain {
	for i := range domains {
		d := strings.ToLower(strings.TrimSpace(domains[i].Name))
		if d == "" {
			continue
		}
		// "*.example.com" or "app.example.com" or "example.com" all sit under "example.com".
		if name == d || strings.HasSuffix(name, "."+d) {
			return &domains[i]
		}
	}
	return nil
}
