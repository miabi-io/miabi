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

package certificate

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/crypto"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestHostMatches(t *testing.T) {
	cases := []struct {
		sans []string
		host string
		want bool
	}{
		{[]string{"app.example.com"}, "app.example.com", true},
		{[]string{"app.example.com"}, "other.example.com", false},
		{[]string{"*.example.com"}, "app.example.com", true},
		{[]string{"*.example.com"}, "a.b.example.com", false}, // only one label
		{[]string{"*.example.com"}, "example.com", false},     // bare apex not covered
		{[]string{"*.example.com"}, "APP.example.com", true},  // case-insensitive (caller lowercases)
		{[]string{"a.com", "*.b.com"}, "x.b.com", true},
		{nil, "app.example.com", false},
		{[]string{"app.example.com"}, "", false},
	}
	for _, c := range cases {
		if got := models.NamesCover(c.sans, c.host); got != c.want {
			t.Errorf("NamesCover(%v, %q) = %v, want %v", c.sans, c.host, got, c.want)
		}
	}
}

// fakeDomains implements DomainLister for the import-gate tests.
type fakeDomains struct{ list []models.Domain }

func (f fakeDomains) ListByWorkspace(uint) ([]models.Domain, error) { return f.list, nil }

// fakeWorkspaces implements WorkspacePrivilege for the import-gate tests.
type fakeWorkspaces struct{ privileged bool }

func (f fakeWorkspaces) FindByID(id uint) (*models.Workspace, error) {
	return &models.Workspace{ID: id, Privileged: f.privileged}, nil
}

func TestValidateAgainstDomains(t *testing.T) {
	meta := &certMeta{commonName: "example.com", dnsNames: []string{"example.com", "*.example.com"}}
	verified := []models.Domain{{Name: "example.com", Verified: true}}

	// No domain registered → blocked.
	s := &Service{domains: fakeDomains{}}
	if err := s.validateAgainstDomains(1, meta); !errors.Is(err, ErrNoDomains) {
		t.Errorf("no domains: got %v, want ErrNoDomains", err)
	}

	// Cert names all covered by a verified domain → ok.
	s = &Service{domains: fakeDomains{list: verified}}
	if err := s.validateAgainstDomains(1, meta); err != nil {
		t.Errorf("covered cert should pass, got %v", err)
	}

	// A SAN for a domain the workspace does not control → blocked.
	other := &certMeta{commonName: "example.com", dnsNames: []string{"example.com", "evil.org"}}
	if err := s.validateAgainstDomains(1, other); !errors.Is(err, ErrDomainMismatch) {
		t.Errorf("uncovered SAN: got %v, want ErrDomainMismatch", err)
	}

	// Nil lister (unwired/tests) skips the checks.
	if err := (&Service{}).validateAgainstDomains(1, other); err != nil {
		t.Errorf("nil domain lister should skip, got %v", err)
	}
}

// Goma serves inline certs from one global map where exact beats ACME, so an unverified name hijacks TLS.
func TestValidateAgainstDomainsRequiresAVerifiedDomain(t *testing.T) {
	meta := &certMeta{commonName: "console.example.com", dnsNames: []string{"console.example.com"}}
	unverified := []models.Domain{{Name: "example.com"}}

	s := &Service{domains: fakeDomains{list: unverified}}
	if err := s.validateAgainstDomains(1, meta); !errors.Is(err, ErrDomainUnverified) {
		t.Fatalf("unverified domain: got %v, want ErrDomainUnverified", err)
	}

	// A privileged workspace may serve an unverified domain, so it may hold a cert for one; the rules must agree.
	s = &Service{domains: fakeDomains{list: unverified}, workspaces: fakeWorkspaces{privileged: true}}
	if err := s.validateAgainstDomains(1, meta); err != nil {
		t.Fatalf("privileged workspace should be allowed, got %v", err)
	}

	// Unwired privilege check means not privileged: this gate fails closed.
	s = &Service{domains: fakeDomains{list: unverified}}
	if err := s.validateAgainstDomains(1, meta); err == nil {
		t.Fatal("an unwired privilege check must not grant the exemption")
	}
}

// A ban outranks verification — that is the point of banning a name.
func TestValidateAgainstDomainsRefusesABannedDomain(t *testing.T) {
	meta := &certMeta{commonName: "app.example.com", dnsNames: []string{"app.example.com"}}
	banned := []models.Domain{{Name: "example.com", Verified: true, Banned: true}}

	for _, privileged := range []bool{false, true} {
		s := &Service{domains: fakeDomains{list: banned}, workspaces: fakeWorkspaces{privileged: privileged}}
		if err := s.validateAgainstDomains(1, meta); !errors.Is(err, ErrDomainBanned) {
			t.Fatalf("banned domain (privileged=%v): got %v, want ErrDomainBanned", privileged, err)
		}
	}
}

func TestCoveringDomain(t *testing.T) {
	domains := []models.Domain{{Name: "Example.com", Verified: true}}
	for _, c := range []struct {
		name string
		want bool
	}{
		{"example.com", true},
		{"app.example.com", true},
		{"*.example.com", true},
		{"example.org", false},
		{"notexample.com", false},
	} {
		got := coveringDomain(c.name, domains) != nil
		if got != c.want {
			t.Errorf("coveringDomain(%q) matched = %v, want %v", c.name, got, c.want)
		}
	}
	// The caller needs the domain itself, not a yes/no, so it can check verified and banned.
	if d := coveringDomain("app.example.com", domains); d == nil || !d.Verified {
		t.Errorf("coveringDomain returned %+v, want the matched domain with its flags", d)
	}
}

func TestParse(t *testing.T) {
	certPEM, keyPEM := genCert(t, "example.com", []string{"example.com", "*.example.com"})

	meta, err := parse(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("parse valid cert: %v", err)
	}
	if meta.commonName != "example.com" {
		t.Errorf("commonName = %q, want example.com", meta.commonName)
	}
	if len(meta.dnsNames) != 2 {
		t.Errorf("dnsNames = %v, want 2 SANs", meta.dnsNames)
	}
	if meta.notAfter.Before(time.Now()) {
		t.Errorf("notAfter %v is in the past", meta.notAfter)
	}

	// Missing material.
	if _, err := parse("", keyPEM); !errors.Is(err, ErrPEMRequired) {
		t.Errorf("parse empty cert: got %v, want ErrPEMRequired", err)
	}

	// Mismatched key (a second, unrelated key).
	_, otherKey := genCert(t, "other.com", nil)
	if _, err := parse(certPEM, otherKey); !errors.Is(err, ErrInvalidPEM) {
		t.Errorf("parse mismatched key: got %v, want ErrInvalidPEM", err)
	}
}

// genCert returns a self-signed cert + key PEM for testing.
func genCert(t *testing.T, cn string, sans []string) (certPEM, keyPEM string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: cn},
		DNSNames:     sans,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
	return certPEM, keyPEM
}

// A certificate serving a cluster's generated URLs can't be deleted out from under them.
func TestDeleteRefusesACertificateServingGeneratedURLs(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Certificate{}); err != nil {
		t.Fatal(err)
	}
	cert := &models.Certificate{WorkspaceID: 1, Name: "wildcard"}
	if err := db.Create(cert).Error; err != nil {
		t.Fatal(err)
	}
	s := NewService(repositories.NewCertificateRepository(db))
	serving := []string{"eu-central"}
	s.SetClusterRefs(func(uint) ([]string, error) { return serving, nil })

	if err := s.Delete(1, cert.ID); !errors.Is(err, ErrServesExternalAccess) {
		t.Fatalf("err = %v, want ErrServesExternalAccess", err)
	}
	serving = nil
	if err := s.Delete(1, cert.ID); err != nil {
		t.Fatalf("delete once no cluster uses it: %v", err)
	}
}

func TestBeginReissueClaimsOnce(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Certificate{}); err != nil {
		t.Fatal(err)
	}
	failed := &models.Certificate{WorkspaceID: 1, Name: "failed", Source: models.CertSourceACME, Status: models.CertStatusFailed, LastError: "NXDOMAIN"}
	imported := &models.Certificate{WorkspaceID: 1, Name: "imported", Source: models.CertSourceImported, Status: models.CertStatusActive}
	for _, c := range []*models.Certificate{failed, imported} {
		if err := db.Create(c).Error; err != nil {
			t.Fatal(err)
		}
	}
	s := NewService(repositories.NewCertificateRepository(db))
	names := []string{"example.com", "*.example.com"}
	stale := time.Now().Add(-6 * time.Minute)

	got, err := s.BeginReissue(1, failed.ID, stale, 7, names)
	if err != nil || got.Status != models.CertStatusIssuing || got.LastError != "" || *got.DNSProviderID != 7 {
		t.Fatalf("first claim: %+v %v", got, err)
	}
	if _, err := s.BeginReissue(1, failed.ID, stale, 7, names); !errors.Is(err, ErrIssuing) {
		t.Fatalf("second claim while issuing: %v", err)
	}
	db.Model(&models.Certificate{}).Where("id = ?", failed.ID).UpdateColumn("updated_at", time.Now().Add(-time.Hour))
	if _, err := s.BeginReissue(1, failed.ID, stale, 7, names); err != nil {
		t.Fatalf("an abandoned attempt must be reclaimable: %v", err)
	}
	if _, err := s.BeginReissue(1, imported.ID, stale, 7, names); !errors.Is(err, ErrNotManaged) {
		t.Fatalf("imported certificate: %v", err)
	}
	if _, err := s.BeginReissue(2, failed.ID, stale, 7, names); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another workspace: %v", err)
	}
	var stored models.Certificate
	db.First(&stored, failed.ID)
	if len(stored.RequestedNames) != 2 {
		t.Fatalf("requested names not stored: %v", stored.RequestedNames)
	}
}

func TestFailManagedSchedulesRetry(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Certificate{}); err != nil {
		t.Fatal(err)
	}
	legacy := &models.Certificate{WorkspaceID: 1, Name: "legacy", Source: models.CertSourceACME, Status: models.CertStatusFailed}
	fresh := &models.Certificate{WorkspaceID: 1, Name: "fresh", Source: models.CertSourceACME, Status: models.CertStatusIssuing}
	active := &models.Certificate{WorkspaceID: 1, Name: "active", Source: models.CertSourceACME, Status: models.CertStatusActive}
	for _, c := range []*models.Certificate{legacy, fresh, active} {
		if err := db.Create(c).Error; err != nil {
			t.Fatal(err)
		}
	}
	s := NewService(repositories.NewCertificateRepository(db))
	var seen []int
	delay := func(n int) time.Duration { seen = append(seen, n); return time.Hour }
	if err := s.FailManaged(1, fresh.ID, "NXDOMAIN", delay); err != nil {
		t.Fatal(err)
	}
	if err := s.FailManaged(1, fresh.ID, "NXDOMAIN", delay); err != nil {
		t.Fatal(err)
	}
	var got models.Certificate
	db.First(&got, fresh.ID)
	if got.IssueAttempts != 2 || got.NextRetryAt == nil || time.Until(*got.NextRetryAt) < 59*time.Minute || len(seen) != 2 || seen[1] != 2 {
		t.Fatalf("schedule: %+v, delays asked for %v", got, seen)
	}
	due, _ := s.ListRetryDue(time.Now())
	if len(due) != 1 || due[0].ID != legacy.ID {
		t.Fatalf("due now: %+v", due)
	}
	if due, _ := s.ListRetryDue(time.Now().Add(2 * time.Hour)); len(due) != 2 {
		t.Fatalf("due later: %d", len(due))
	}
}

type fakeDomainRefs struct{ list []models.Domain }

func (f *fakeDomainRefs) ListByCertificate(uint, uint) ([]models.Domain, error) { return f.list, nil }

func TestDeleteRefusesACertificateADomainServes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Certificate{}); err != nil {
		t.Fatal(err)
	}
	cert := &models.Certificate{WorkspaceID: 1, Name: "wildcard"}
	if err := db.Create(cert).Error; err != nil {
		t.Fatal(err)
	}
	s := NewService(repositories.NewCertificateRepository(db))
	refs := &fakeDomainRefs{list: []models.Domain{{Name: "shop.example.com"}}}
	s.SetDomainRefs(refs)
	if err := s.Delete(1, cert.ID); !errors.Is(err, ErrInUse) {
		t.Fatalf("err = %v, want ErrInUse", err)
	}
	refs.list = nil
	if err := s.Delete(1, cert.ID); err != nil {
		t.Fatalf("delete once no domain uses it: %v", err)
	}
}

func TestBeginManagedWithoutAProvider(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Certificate{}); err != nil {
		t.Fatal(err)
	}
	s := NewService(repositories.NewCertificateRepository(db))
	c, err := s.BeginManaged(1, "shop", nil, true, []string{"shop.example.com"})
	if err != nil || c.DNSProviderID != nil {
		t.Fatalf("provider-less row = %+v, %v", c, err)
	}
	pid := uint(7)
	c, err = s.BeginManaged(1, "shop", &pid, true, []string{"shop.example.com"})
	if err != nil || c.DNSProviderID == nil || *c.DNSProviderID != 7 {
		t.Fatalf("re-request with a provider = %+v, %v", c, err)
	}
	pid = 9
	if *c.DNSProviderID != 7 {
		t.Error("the row aliases the caller's provider id")
	}
}

func TestReplaceSlugsARename(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Certificate{}); err != nil {
		t.Fatal(err)
	}
	crypto.Init("test-master-key-for-replace")
	s := NewService(repositories.NewCertificateRepository(db))
	certPEM, keyPEM := genCert(t, "shop.example.com", []string{"shop.example.com"})
	c, err := s.Import(1, "shop", "", certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Import(1, "taken", "", certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}
	got, err := s.Replace(1, c.ID, "Shop.Example.com", certPEM, keyPEM)
	if err != nil || got.Name != "shop-example-com" {
		t.Fatalf("rename = %+v, %v", got, err)
	}
	if _, err := s.Replace(1, c.ID, "taken", certPEM, keyPEM); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("rename onto another certificate = %v", err)
	}
}
