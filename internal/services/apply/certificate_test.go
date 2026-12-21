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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	d "github.com/miabi-io/miabi/internal/declarative"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/certificate"
	"github.com/miabi-io/miabi/internal/services/crypto"
	"github.com/miabi-io/miabi/internal/services/domain"
	"github.com/miabi-io/miabi/internal/services/managedcert"
	"github.com/miabi-io/miabi/internal/services/secret"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func testCert(t *testing.T, sans ...string) (certPEM, keyPEM string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: sans[0]}, DNSNames: sans,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kder, _ := x509.MarshalECPrivateKey(key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}))
}

type fakeRouteRefs struct{ routes []models.Route }

func (f *fakeRouteRefs) RoutesUsingCertificate(_, certID uint) ([]models.Route, error) {
	var out []models.Route
	for _, r := range f.routes {
		if r.CertificateID != nil && *r.CertificateID == certID {
			out = append(out, r)
		}
	}
	return out, nil
}

var certDBs int

type certFixture struct {
	s       *Service
	db      *gorm.DB
	domains *repositories.DomainRepository
	refs    *fakeRouteRefs
}

func certService(t *testing.T) *certFixture {
	t.Helper()
	crypto.Init("test-master-key-for-certificates")
	certDBs++
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), certDBs)), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE secrets (
		uid text, id integer PRIMARY KEY AUTOINCREMENT, workspace_id integer,
		name text, display_name text, value_enc text, description text,
		version integer DEFAULT 1, updated_by_id integer, managed integer DEFAULT 0,
		owner_kind text, owner_id integer, sealed_fp text, sealed_key_version integer DEFAULT 0, metadata text, created_at datetime, updated_at datetime
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Certificate{}, &models.Domain{}); err != nil {
		t.Fatal(err)
	}
	domainRepo := repositories.NewDomainRepository(db)
	certs := certificate.NewService(repositories.NewCertificateRepository(db))
	refs := &fakeRouteRefs{}
	certs.SetRouteRefs(refs)
	certs.SetDomains(domainRepo)
	certs.SetDomainRefs(domainRepo)
	doms := domain.NewService(domainRepo)
	doms.SetCertificates(certs)
	managed := managedcert.NewService(certs, nil, domainRepo, nil, "", "", time.Hour)
	s := &Service{certificates: certs, managedCerts: managed, domains: doms, secrets: secret.NewService(repositories.NewSecretRepository(db))}
	return &certFixture{s: s, db: db, domains: domainRepo, refs: refs}
}

func (f *certFixture) domain(t *testing.T, name string, verified bool) *models.Domain {
	t.Helper()
	dm := &models.Domain{WorkspaceID: 1, Name: name, TLSMode: models.DomainTLSACME, Verified: verified, VerificationToken: "t"}
	if err := f.domains.Create(dm); err != nil {
		t.Fatal(err)
	}
	return dm
}

func parseOne(t *testing.T, doc string) (*d.ResourceSet, d.Resource) {
	t.Helper()
	set, err := d.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	all := set.All()
	return set, all[len(all)-1]
}

func importDoc(certPEM string) string {
	return "apiVersion: miabi.io/v1\nkind: Certificate\nmetadata: { name: partner, labels: { team: edge } }\nspec:\n  import:\n    keySecretRef: partner-key\n    certificate: |\n      " +
		strings.ReplaceAll(strings.TrimSpace(certPEM), "\n", "\n      ") + "\n"
}

func TestImportedCertificateConverges(t *testing.T) {
	f := certService(t)
	f.domain(t, "partner.example.com", true)
	certPEM, keyPEM := testCert(t, "partner.example.com")
	if _, err := f.s.secrets.Create(1, "partner-key", keyPEM, "", nil); err != nil {
		t.Fatal(err)
	}
	set, desired := parseOne(t, importDoc(certPEM))
	create := d.Change{Action: d.ActionCreate, Kind: d.KindCertificate, Name: "partner"}
	if err := f.s.applyCertificate(context.Background(), 1, create, desired, set); err != nil {
		t.Fatal(err)
	}
	stored, err := f.s.certificates.GetByName(1, "partner")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Metadata[models.MetaManagedBy] != ManagedByApply || stored.Metadata["team"] != "edge" {
		t.Errorf("metadata = %v", stored.Metadata)
	}

	actual := d.NewResourceSet()
	if _, err := f.s.snapshotCertificates(1, actual); err != nil {
		t.Fatal(err)
	}
	if p := d.BuildPlan(set, actual, d.PlanOptions{}); p.HasChanges() {
		t.Fatalf("re-apply should be a noop: %+v", p.Changes)
	}

	rotated, rotatedKey := testCert(t, "partner.example.com")
	sec, _ := f.s.findSecret(1, "partner-key")
	if _, err := f.s.secrets.Update(1, sec.ID, rotatedKey, "", nil); err != nil {
		t.Fatal(err)
	}
	set, desired = parseOne(t, importDoc(rotated))
	p := d.BuildPlan(set, actual, d.PlanOptions{})
	if len(p.Changes) != 1 || p.Changes[0].Action != d.ActionUpdate {
		t.Fatalf("rotation should be one update: %+v", p.Changes)
	}
	if err := f.s.applyCertificate(context.Background(), 1, p.Changes[0], desired, set); err != nil {
		t.Fatal(err)
	}
	stored, _ = f.s.certificates.GetByName(1, "partner")
	if d.CertificateFingerprint(stored.CertPEM) != d.CertificateFingerprint(rotated) {
		t.Error("rotation did not store the new certificate")
	}
	for _, c := range p.Changes {
		for _, fd := range c.Fields {
			if strings.Contains(fd.From+fd.To, "PRIVATE") || strings.Contains(fd.From+fd.To, "BEGIN") {
				t.Errorf("PEM in plan: %+v", fd)
			}
		}
	}
}

func TestImportedCertificateNeedsItsKey(t *testing.T) {
	f := certService(t)
	f.domain(t, "partner.example.com", true)
	certPEM, _ := testCert(t, "partner.example.com")
	set, desired := parseOne(t, importDoc(certPEM))
	err := f.s.applyCertificate(context.Background(), 1, d.Change{Action: d.ActionCreate, Kind: d.KindCertificate, Name: "partner"}, desired, set)
	if !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), "keySecretRef") {
		t.Fatalf("err = %v", err)
	}
}

func TestRotationWithAStaleKeyNamesTheSecret(t *testing.T) {
	f := certService(t)
	f.domain(t, "partner.example.com", true)
	certPEM, keyPEM := testCert(t, "partner.example.com")
	if _, err := f.s.secrets.Create(1, "partner-key", keyPEM, "", nil); err != nil {
		t.Fatal(err)
	}
	set, desired := parseOne(t, importDoc(certPEM))
	if err := f.s.applyCertificate(context.Background(), 1, d.Change{Action: d.ActionCreate, Kind: d.KindCertificate, Name: "partner"}, desired, set); err != nil {
		t.Fatal(err)
	}
	rotated, _ := testCert(t, "partner.example.com")
	set, desired = parseOne(t, importDoc(rotated))
	err := f.s.applyCertificate(context.Background(), 1, d.Change{Action: d.ActionUpdate, Kind: d.KindCertificate, Name: "partner"}, desired, set)
	if !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), `"partner-key"`) || !strings.Contains(err.Error(), "SealedSecret") {
		t.Fatalf("err = %v", err)
	}
}

const acmeDoc = "apiVersion: miabi.io/v1\nkind: Certificate\nmetadata: { name: shop-wildcard }\nspec: { acme: { domain: shop.example.com, wildcard: true } }\n"

// A declared certificate whose domain is not ready waits without spending the CA's retry budget.
func TestDeclaredACMECertificateWaitsForItsDomain(t *testing.T) {
	f := certService(t)
	f.domain(t, "shop.example.com", false)
	set, desired := parseOne(t, acmeDoc)
	if err := f.s.applyCertificate(context.Background(), 1, d.Change{Action: d.ActionCreate, Kind: d.KindCertificate, Name: "shop-wildcard"}, desired, set); err != nil {
		t.Fatalf("an unverified domain must not fail the apply: %v", err)
	}
	c, err := f.s.certificates.GetByName(1, "shop-wildcard")
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != models.CertStatusFailed || c.IssueAttempts != 0 || c.NextRetryAt == nil || time.Until(*c.NextRetryAt) > 20*time.Minute {
		t.Fatalf("waiting row = status %s, attempts %d, next %v", c.Status, c.IssueAttempts, c.NextRetryAt)
	}
	if !strings.Contains(c.LastError, "not verified") {
		t.Errorf("last error = %q", c.LastError)
	}

	f.db.Model(&models.Certificate{}).Where("id = ?", c.ID).Update("next_retry_at", time.Now().Add(-time.Minute))
	for range 3 {
		f.s.managedCerts.RetryFailed()
	}
	c, _ = f.s.certificates.GetByName(1, "shop-wildcard")
	if c.IssueAttempts != 0 || time.Until(*c.NextRetryAt) > 20*time.Minute {
		t.Fatalf("retries before the CA must not back off: attempts %d, next %v", c.IssueAttempts, c.NextRetryAt)
	}

	actual := d.NewResourceSet()
	if _, err := f.s.snapshotCertificates(1, actual); err != nil {
		t.Fatal(err)
	}
	if p := d.BuildPlan(set, actual, d.PlanOptions{}); p.HasChanges() {
		t.Fatalf("a waiting certificate is runtime state, not drift: %+v", p.Changes)
	}
	off, _ := parseOne(t, strings.Replace(acmeDoc, "wildcard: true", "wildcard: true, autoRenew: false", 1))
	p := d.BuildPlan(off, actual, d.PlanOptions{})
	if len(p.Changes) != 1 || p.Changes[0].Fields[0].Field != "acme.autoRenew" {
		t.Fatalf("autoRenew change: %+v", p.Changes)
	}
	if err := f.s.applyCertificate(context.Background(), 1, p.Changes[0], off.All()[0], off); err != nil {
		t.Fatal(err)
	}
	if c, _ = f.s.certificates.GetByName(1, "shop-wildcard"); c.AutoRenew || c.Status != models.CertStatusFailed {
		t.Errorf("autoRenew flip must not re-issue: auto %v, status %s", c.AutoRenew, c.Status)
	}
}

func TestCertificateSourceIsImmutable(t *testing.T) {
	f := certService(t)
	ch := d.Change{Action: d.ActionUpdate, Kind: d.KindCertificate, Name: "c", Fields: []d.FieldDiff{{Field: "source", From: "import", To: "acme"}}}
	set, desired := parseOne(t, acmeDoc)
	err := f.s.applyCertificate(context.Background(), 1, ch, desired, set)
	if !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), "Delete it and apply again") {
		t.Fatalf("err = %v", err)
	}
}

func (f *certFixture) attached(t *testing.T) (*models.Domain, *models.Certificate) {
	t.Helper()
	dm := f.domain(t, "shop.example.com", true)
	set, desired := parseOne(t, acmeDoc)
	if err := f.s.applyCertificate(context.Background(), 1, d.Change{Action: d.ActionCreate, Kind: d.KindCertificate, Name: "shop-wildcard"}, desired, set); err != nil {
		t.Fatal(err)
	}
	c, _ := f.s.certificates.GetByName(1, "shop-wildcard")
	if _, err := f.s.domains.SetCertificate(context.Background(), 1, dm.ID, &c.ID); err != nil {
		t.Fatal(err)
	}
	return dm, c
}

func TestDeleteCertificateDetachesWhatTheRunDrops(t *testing.T) {
	ctx := context.Background()
	del := d.Change{Action: d.ActionDelete, Kind: d.KindCertificate, Name: "shop-wildcard"}

	f := certService(t)
	f.attached(t)
	still, _ := parseOne(t, "apiVersion: miabi.io/v1\nkind: Domain\nmetadata: { name: shop.example.com }\nspec: { tls: { certificate: shop-wildcard } }\n")
	if err := f.s.applyCertificate(ctx, 1, del, d.Resource{}, still); !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), "domain shop.example.com") {
		t.Fatalf("a domain the run still points at must hold the delete: %v", err)
	}
	if err := f.s.applyCertificate(ctx, 1, del, d.Resource{}, nil); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("a referrer the run does not declare must hold the delete: %v", err)
	}
	dropped, _ := parseOne(t, "apiVersion: miabi.io/v1\nkind: Domain\nmetadata: { name: shop.example.com }\n")
	if err := f.s.applyCertificate(ctx, 1, del, d.Resource{}, dropped); err != nil {
		t.Fatalf("removing the certificate with its last reference must succeed: %v", err)
	}
	if dm, _ := f.s.findDomain(1, "shop.example.com"); dm.CertificateID != nil {
		t.Error("domain still linked")
	}

	f = certService(t)
	_, c := f.attached(t)
	f.s.domains.SetCertificate(ctx, 1, 1, nil)
	f.refs.routes = []models.Route{{Name: "web", CertificateID: &c.ID}}
	routeStill, _ := parseOne(t, "apiVersion: miabi.io/v1\nkind: Application\nmetadata: { name: web }\nspec: { image: nginx }\n---\n"+
		"apiVersion: miabi.io/v1\nkind: Route\nmetadata: { name: web }\nspec: { hosts: [shop.example.com], app: web, tls: { certificate: shop-wildcard } }\n")
	if err := f.s.applyCertificate(ctx, 1, del, d.Resource{}, routeStill); !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), "route web") {
		t.Fatalf("a route the run still points at must hold the delete: %v", err)
	}
}

func TestDomainCertificateLinks(t *testing.T) {
	ctx, run := withRunState(context.Background())
	f := certService(t)
	dm := f.domain(t, "shop.example.com", true)
	set, err := d.Parse([]byte("apiVersion: miabi.io/v1\nkind: Domain\nmetadata: { name: shop.example.com }\nspec: { tls: { certificate: shop-wildcard } }\n---\n" + acmeDoc))
	if err != nil {
		t.Fatal(err)
	}
	dr, _ := set.Get("Domain/shop.example.com")
	if err := f.s.linkDomainCertificate(ctx, 1, dm, dr.Domain, set); err != nil {
		t.Fatal(err)
	}
	if len(run.domainLinks) != 1 {
		t.Fatalf("a certificate declared in the same run defers the link: %+v", run.domainLinks)
	}
	cr, _ := set.Get("Certificate/shop-wildcard")
	if err := f.s.applyCertificate(ctx, 1, d.Change{Action: d.ActionCreate, Kind: d.KindCertificate, Name: "shop-wildcard"}, cr, set); err != nil {
		t.Fatal(err)
	}
	if fails := f.s.linkDeferredDomains(ctx, 1, run); len(fails) != 0 {
		t.Fatalf("deferred link: %+v", fails)
	}
	linked, _ := f.s.findDomain(1, "shop.example.com")
	if linked.CertificateID == nil || linked.TLSMode != models.DomainTLSCustom {
		t.Fatalf("domain = %+v", linked)
	}

	actual := d.NewResourceSet()
	names, _ := f.s.snapshotCertificates(1, actual)
	actual.Add(d.Resource{APIVersion: d.APIVersion, Kind: d.KindDomain, Metadata: d.Meta{Name: linked.Name},
		Domain: &d.DomainSpec{TLS: d.DomainTLSOf(string(linked.TLSMode), names[*linked.CertificateID])}})
	if p := d.BuildPlan(set, actual, d.PlanOptions{}); p.HasChanges() {
		t.Fatalf("linked domain should be in sync: %+v", p.Changes)
	}

	unknown, _ := parseOne(t, "apiVersion: miabi.io/v1\nkind: Domain\nmetadata: { name: shop.example.com }\nspec: { tls: { certificate: nope } }\n")
	if err := f.s.linkDomainCertificate(ctx, 1, linked, unknown.All()[0].Domain, unknown); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("unknown certificate = %v", err)
	}
	if err := f.s.linkDomainCertificate(ctx, 1, linked, &d.DomainSpec{}, nil); err != nil {
		t.Fatal(err)
	}
	if again, _ := f.s.findDomain(1, "shop.example.com"); again.CertificateID != nil {
		t.Error("dropping tls.certificate should detach it")
	}
}

func TestPruneLeavesConsoleCertificates(t *testing.T) {
	actual := d.NewResourceSet()
	for _, c := range []models.Certificate{
		{Name: "declared", Metadata: models.Metadata{models.MetaManagedBy: ManagedByGitOps, models.MetaGitOpsSource: "3"}},
		{Name: "console"},
	} {
		actual.Add(d.Resource{APIVersion: d.APIVersion, Kind: d.KindCertificate, Metadata: meta("", c.Name, c.Metadata), Certificate: certificateSpecOf(&c)})
	}
	p := d.BuildPlan(d.NewResourceSet(), actual, d.PlanOptions{Prune: true, PruneManagedBy: ManagedByGitOps, PruneGitOpsSource: "3"})
	if len(p.Changes) != 1 || p.Changes[0].Name != "declared" || p.Changes[0].Action != d.ActionDelete {
		t.Fatalf("prune = %+v", p.Changes)
	}
}
