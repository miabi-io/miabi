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

package apply

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/miabi-io/miabi/internal/declarative"
	"github.com/miabi-io/miabi/internal/models"
	certificatesvc "github.com/miabi-io/miabi/internal/services/certificate"
	"github.com/miabi-io/miabi/internal/services/managedcert"
)

// SetManagedCertificates wires kind: Certificate with an acme source.
func (s *Service) SetManagedCertificates(m *managedcert.Service) { s.managedCerts = m }

func (s *Service) snapshotCertificates(workspaceID uint, set *declarative.ResourceSet) (map[uint]string, error) {
	names := map[uint]string{}
	if s.certificates == nil {
		return names, nil
	}
	certs, err := s.certificates.List(workspaceID)
	if err != nil {
		return nil, fmt.Errorf("snapshot certificates: %w", err)
	}
	for i := range certs {
		c := &certs[i]
		names[c.ID] = c.Name
		set.Add(declarative.Resource{
			APIVersion: declarative.APIVersion, Kind: declarative.KindCertificate,
			Metadata:    meta("", c.Name, c.Metadata),
			Certificate: certificateSpecOf(c),
		})
	}
	return names, nil
}

// The PEM and key never enter the snapshot: an imported certificate is known by its fingerprint only.
func certificateSpecOf(c *models.Certificate) *declarative.CertificateSpec {
	if c.Source != models.CertSourceACME {
		return &declarative.CertificateSpec{Import: &declarative.CertificateImportSpec{}, CertFP: declarative.CertificateFingerprint(c.CertPEM)}
	}
	names := c.RequestedNames
	if len(names) == 0 {
		names = c.DNSNames
	}
	acme := &declarative.CertificateACMESpec{AutoRenew: &c.AutoRenew}
	if len(names) > 0 {
		acme.Domain = strings.TrimPrefix(strings.ToLower(names[0]), "*.")
		for _, n := range names {
			acme.Wildcard = acme.Wildcard || strings.EqualFold(n, "*."+acme.Domain)
		}
	}
	return &declarative.CertificateSpec{ACME: acme}
}

func (s *Service) applyCertificate(ctx context.Context, workspaceID uint, ch declarative.Change, desired declarative.Resource, set *declarative.ResourceSet) error {
	if s.certificates == nil {
		return fmt.Errorf("%w: %s", ErrUnsupportedKind, declarative.KindCertificate)
	}
	if ch.Action == declarative.ActionDelete {
		return s.deleteCertificate(ctx, workspaceID, ch.Name, set)
	}
	if ch.Action == declarative.ActionUpdate {
		if err := refuseImmutable(ch); err != nil {
			return err
		}
	}
	spec := desired.Certificate
	if spec == nil {
		return fmt.Errorf("%w: certificate %q: spec is required", ErrInvalidManifest, ch.Name)
	}
	var cert *models.Certificate
	var err error
	if a := spec.ACME; a != nil {
		if s.managedCerts == nil {
			return fmt.Errorf("%w: certificate %q: issued certificates are not available on this install", ErrUnsupportedKind, ch.Name)
		}
		cert, err = s.managedCerts.Declare(workspaceID, ch.Name, a.Domain, a.Wildcard, a.AutoRenewOn())
	} else {
		cert, err = s.importCertificate(workspaceID, ch, spec.Import)
	}
	if err != nil {
		return certificateErr(ch.Name, err)
	}
	md := tagSource(ctx, models.SetBuiltin(models.SanitizeUserMetadata(desired.Metadata.Labels), models.MetaManagedBy, managedBy(ctx)))
	if ch.Action == declarative.ActionUpdate {
		md = claim(ctx, models.MergeUserMetadata(cert.Metadata, desired.Metadata.Labels))
	}
	return s.certificates.SetMetadata(workspaceID, cert.ID, md)
}

// The key is read from the vault on every write and never kept anywhere else in the engine.
func (s *Service) importCertificate(workspaceID uint, ch declarative.Change, spec *declarative.CertificateImportSpec) (*models.Certificate, error) {
	sec, err := s.findSecret(workspaceID, spec.KeySecretRef)
	if err != nil {
		return nil, fmt.Errorf("%w: certificate %q: keySecretRef %q names no Secret or SealedSecret in this workspace", ErrInvalidManifest, ch.Name, spec.KeySecretRef)
	}
	key, err := s.secrets.Reveal(workspaceID, sec.ID)
	if err != nil {
		return nil, fmt.Errorf("certificate %q: read key %q: %w", ch.Name, spec.KeySecretRef, err)
	}
	if ch.Action == declarative.ActionCreate {
		return s.certificates.Import(workspaceID, ch.Name, "", spec.Certificate, key)
	}
	cur, err := s.certificates.GetByName(workspaceID, ch.Name)
	if err != nil {
		return nil, err
	}
	cert, err := s.certificates.Rotate(workspaceID, cur.ID, spec.Certificate, key)
	if errors.Is(err, certificatesvc.ErrInvalidPEM) {
		return nil, fmt.Errorf("%w: certificate %q: the key in %q does not match the new certificate; apply never rewrites a plain Secret's value, so rotate the key with a SealedSecret or in the vault", ErrInvalidManifest, ch.Name, spec.KeySecretRef)
	}
	return cert, err
}

func certificateErr(name string, err error) error {
	switch {
	case errors.Is(err, ErrInvalidManifest), errors.Is(err, ErrUnsupportedKind):
		return err
	case errors.Is(err, certificatesvc.ErrInvalidPEM), errors.Is(err, certificatesvc.ErrPEMRequired),
		errors.Is(err, certificatesvc.ErrNameTaken), errors.Is(err, certificatesvc.ErrDomainMismatch),
		errors.Is(err, certificatesvc.ErrNoDomains), errors.Is(err, certificatesvc.ErrDomainBanned):
		return fmt.Errorf("%w: certificate %q: %v", ErrInvalidManifest, name, err)
	}
	return fmt.Errorf("certificate %q: %w", name, err)
}

// Deletes run before updates, so a reference this same apply drops is still stored: detach those first, refuse the rest.
func (s *Service) deleteCertificate(ctx context.Context, workspaceID uint, name string, set *declarative.ResourceSet) error {
	cert, err := s.certificates.GetByName(workspaceID, name)
	if err != nil {
		return fmt.Errorf("certificate %q: %w", name, err)
	}
	routes, err := s.certificates.Usage(workspaceID, cert.ID)
	if err != nil {
		return err
	}
	domains, err := s.certificates.UsageDomains(workspaceID, cert.ID)
	if err != nil {
		return err
	}
	var held []string
	for i := range routes {
		if dr, ok := declaredElsewhere(set, declarative.KindRoute, routes[i].Name); !ok || dr.Route == nil || dr.Route.TLSCertificate() == name {
			held = append(held, "route "+routes[i].Name)
		}
	}
	for i := range domains {
		if dr, ok := declaredElsewhere(set, declarative.KindDomain, domains[i].Name); !ok || dr.Domain == nil || dr.Domain.TLSCertificate() == name {
			held = append(held, "domain "+domains[i].Name)
		}
	}
	if len(held) > 0 {
		return fmt.Errorf("%w: certificate %q is still served by %s; detach it there first", ErrInvalidManifest, name, strings.Join(held, ", "))
	}
	for i := range routes {
		if err := s.routes.DetachCertificate(ctx, workspaceID, routes[i].ID); err != nil {
			return fmt.Errorf("certificate %q: detach from route %q: %w", name, routes[i].Name, err)
		}
	}
	for i := range domains {
		if _, err := s.domains.SetCertificate(ctx, workspaceID, domains[i].ID, nil); err != nil {
			return fmt.Errorf("certificate %q: detach from domain %q: %w", name, domains[i].Name, err)
		}
	}
	if err := s.certificates.Delete(workspaceID, cert.ID); err != nil {
		return certificateErr(name, err)
	}
	return nil
}

// A referrer the run does not declare is not this run's to change.
func declaredElsewhere(set *declarative.ResourceSet, kind declarative.Kind, name string) (declarative.Resource, bool) {
	if set == nil {
		return declarative.Resource{}, false
	}
	return set.Get(string(kind) + "/" + name)
}

type domainLink struct {
	domain, certificate string
}

// A certificate declared in the same set may not exist yet: its domain links once the certificate rank has run.
func (s *Service) linkDomainCertificate(ctx context.Context, workspaceID uint, d *models.Domain, spec *declarative.DomainSpec, set *declarative.ResourceSet) error {
	name := spec.TLSCertificate()
	if name == "" {
		if d.CertificateID == nil {
			return nil
		}
		_, err := s.domains.SetCertificate(ctx, workspaceID, d.ID, nil)
		return err
	}
	if s.certificates == nil {
		return fmt.Errorf("%w: domain %q: certificates are not available on this install", ErrUnsupportedKind, d.Name)
	}
	if c, err := s.certificates.GetByName(workspaceID, name); err == nil {
		return s.attachDomainCertificate(ctx, workspaceID, d, c)
	}
	if set != nil && set.Has(declarative.KindCertificate, name) {
		if st := runStateOf(ctx); st != nil {
			st.mu.Lock()
			st.domainLinks = append(st.domainLinks, domainLink{domain: d.Name, certificate: name})
			st.mu.Unlock()
			return nil
		}
	}
	return fmt.Errorf("%w: domain %q references certificate %q, which does not exist in this workspace; declare a Certificate or import one",
		ErrInvalidManifest, d.Name, name)
}

func (s *Service) attachDomainCertificate(ctx context.Context, workspaceID uint, d *models.Domain, c *models.Certificate) error {
	if d.CertificateID != nil && *d.CertificateID == c.ID {
		return nil
	}
	if _, err := s.domains.SetCertificate(ctx, workspaceID, d.ID, &c.ID); err != nil {
		return fmt.Errorf("%w: domain %q: certificate %q: %v", ErrInvalidManifest, d.Name, c.Name, err)
	}
	return nil
}

func (s *Service) linkDeferredDomains(ctx context.Context, workspaceID uint, run *runState) []Failure {
	var out []Failure
	for _, l := range run.domainLinks {
		fail := func(err error) {
			out = append(out, Failure{Kind: string(declarative.KindDomain), Name: l.domain, Action: "link", Error: err.Error()})
		}
		d, err := s.findDomain(workspaceID, l.domain)
		if err != nil {
			fail(err)
			continue
		}
		c, err := s.certificates.GetByName(workspaceID, l.certificate)
		if err != nil {
			fail(fmt.Errorf("certificate %q was not created, so the domain serves gateway ACME certificates", l.certificate))
			continue
		}
		if err := s.attachDomainCertificate(ctx, workspaceID, d, c); err != nil {
			fail(err)
		}
	}
	return out
}
