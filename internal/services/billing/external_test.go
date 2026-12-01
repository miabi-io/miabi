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
	"slices"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/crypto"
	"github.com/miabi-io/miabi/internal/services/dnsprovider"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

type fakeExternal struct {
	cluster  models.Cluster
	pinned   bool
	domains  map[string]*models.Domain
	certs    map[string]*models.Certificate
	requests int
	reissues int
	nextID   uint
}

func (f *fakeExternal) deps(ws uint) ExternalDeps {
	return ExternalDeps{
		SystemWorkspace: func() (uint, error) { return ws, nil },
		Cluster:         func() (*models.Cluster, error) { c := f.cluster; return &c, nil },
		SetDomain: func(d string) error {
			if f.pinned {
				return ErrClusterExternalPinned
			}
			if d != f.cluster.ExternalBaseDomain {
				f.cluster.ExternalBaseDomain, f.cluster.ExternalCertificateID = d, nil
			}
			return nil
		},
		SetCertificate: func(id uint) error { f.cluster.ExternalCertificateID = &id; return nil },
		Domains:        f,
		Certificates:   fakeCerts{f},
	}
}

func (f *fakeExternal) FindByName(_ uint, name string) (*models.Domain, error) {
	return f.domains[name], nil
}

func (f *fakeExternal) Create(ws uint, name string) (*models.Domain, error) {
	f.nextID++
	d := &models.Domain{ID: f.nextID, WorkspaceID: ws, Name: name}
	f.domains[name] = d
	return d, nil
}

func (f *fakeExternal) ConnectToProvider(uint, *models.DNSProvider) (int, error) { return 0, nil }

func (f *fakeExternal) Verify(_ context.Context, _ uint, id uint) (*models.Domain, error) {
	for _, d := range f.domains {
		if d.ID == id {
			d.Verified = true
			return d, nil
		}
	}
	return nil, errors.New("no domain")
}

type fakeCerts struct{ f *fakeExternal }

func (c fakeCerts) FindByName(_ uint, name string) (*models.Certificate, error) {
	return c.f.certs[name], nil
}

func (c fakeCerts) Request(ws, _ uint, name string) (*models.Certificate, error) {
	c.f.requests++
	cert := c.f.certs[name]
	if cert == nil {
		c.f.nextID++
		cert = &models.Certificate{ID: c.f.nextID, WorkspaceID: ws, Name: name}
		c.f.certs[name] = cert
	}
	cert.Status, cert.LastError, cert.UpdatedAt = models.CertStatusIssuing, "", time.Now()
	return cert, nil
}

func (c fakeCerts) Reissue(_, id uint) (*models.Certificate, error) {
	for _, cert := range c.f.certs {
		if cert.ID == id {
			if cert.Status == models.CertStatusIssuing {
				return nil, ErrCertificateIssuing
			}
			c.f.reissues++
			cert.Status, cert.LastError = models.CertStatusIssuing, ""
			return cert, nil
		}
	}
	return nil, errors.New("not found")
}

func TestExternalDomain(t *testing.T) {
	ctx := context.Background()
	db := accountsDB(t)
	if err := db.AutoMigrate(&models.Setting{}, &models.DNSProvider{}, &models.Domain{}, &models.DNSRecord{}); err != nil {
		t.Fatal(err)
	}
	crypto.Init("dns-test-secret-0123456789abcdef0123")
	settings := repositories.NewSettingRepository(db)
	s := NewService(db, repositories.NewUserRepository(db), nil, repositories.NewPlanRepository(db), settings, EnrolmentInfo{})
	s.async = func(f func()) { f() }
	sys := models.Workspace{Name: "system", System: true}
	if err := db.Create(&sys).Error; err != nil {
		t.Fatal(err)
	}
	isCode := func(err error, want *CodedError) bool {
		var ce *CodedError
		return errors.As(err, &ce) && ce.Code() == want.Code()
	}
	push := ExternalDomainPush{Domain: "fra1.miabi.app", DNSAPIToken: "mdns_platform"}

	if _, err := s.PushExternalDomain(ctx, push); !isCode(err, ErrExternalUnavailable) {
		t.Fatalf("not wired: %v", err)
	}
	f := &fakeExternal{domains: map[string]*models.Domain{}, certs: map[string]*models.Certificate{}}
	providers := dnsprovider.NewService(repositories.NewDNSProviderRepository(db), repositories.NewDNSRecordRepository(db), repositories.NewDomainRepository(db))
	s.SetConsoleDNS(providers, &recordingConnector{})
	s.SetExternal(f.deps(sys.ID))
	if _, err := s.ExternalDomain(); !isCode(err, ErrExternalNotConfigured) {
		t.Fatalf("get before any push: %v", err)
	}
	if _, err := s.PushExternalDomain(ctx, push); !isCode(err, ErrNotConnected) {
		t.Fatalf("before enrolment: %v", err)
	}
	if err := settings.BulkUpsert([]models.Setting{{Key: SettingConsoleURL, Value: "https://console.example.com", Type: models.SettingTypeString}}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "*.fra1.miabi.app", "localhost", "FRA1 .app"} {
		if _, err := s.PushExternalDomain(ctx, ExternalDomainPush{Domain: bad, DNSAPIToken: "x"}); !isCode(err, ErrExternalInvalid) {
			t.Errorf("domain %q: %v", bad, err)
		}
	}
	if _, err := s.PushExternalDomain(ctx, ExternalDomainPush{Domain: "fra1.miabi.app"}); !isCode(err, ErrExternalToken) {
		t.Fatalf("first push without a token: %v", err)
	}
	f.pinned = true
	if _, err := s.PushExternalDomain(ctx, push); !isCode(err, ErrExternalPinned) {
		t.Fatalf("pinned by the environment: %v", err)
	}
	f.pinned = false

	v, err := s.PushExternalDomain(ctx, push)
	if err != nil || v.Domain != "fra1.miabi.app" || v.ClusterDomain != "fra1.miabi.app" {
		t.Fatalf("push: %+v %v", v, err)
	}
	p, _ := providers.ConsoleProvider(sys.ID)
	if p == nil || !slices.Equal(p.Zones, []string{"fra1.miabi.app"}) || providers.PublicCredentials(p)["server_url"] != "https://console.example.com/dns/api/v1" {
		t.Fatalf("system workspace provider: %+v", p)
	}
	if d := f.domains["fra1.miabi.app"]; d == nil || !d.Verified || f.requests != 1 {
		t.Fatalf("domain not verified or certificate not requested: %+v, %d requests", d, f.requests)
	}

	if err := s.ReconcileExternal(ctx); err != nil || f.requests != 1 || f.cluster.ExternalCertificateID != nil {
		t.Fatalf("issuing certificate: %v, %d requests, serving %v", err, f.requests, f.cluster.ExternalCertificateID)
	}
	cert := f.certs[externalCertName("fra1.miabi.app")]
	cert.Status, cert.NotAfter = models.CertStatusActive, time.Now().Add(90*24*time.Hour)
	if err := s.ReconcileExternal(ctx); err != nil || f.cluster.ExternalCertificateID == nil || *f.cluster.ExternalCertificateID != cert.ID {
		t.Fatalf("active certificate not served: %v %v", err, f.cluster.ExternalCertificateID)
	}
	if v, _ := s.ExternalDomain(); v.Certificate == nil || !v.Certificate.Serving || v.Certificate.NotAfter == nil || !v.Verified {
		t.Fatalf("view: %+v", v)
	}

	cert.Status, cert.LastError, cert.UpdatedAt = models.CertStatusFailed, "rate limited", time.Now()
	if s.ReconcileExternal(ctx); f.requests != 1 {
		t.Fatal("a failed issuance was retried within the hour")
	}
	if v, err := s.ReissueExternalCertificate(ctx); err != nil || f.reissues != 1 || v.Certificate == nil || v.Certificate.Status != models.CertStatusIssuing {
		t.Fatalf("manual retry inside the hour: %+v %v", v, err)
	}
	if _, err := s.ReissueExternalCertificate(ctx); !isCode(err, ErrExternalIssuing) {
		t.Fatalf("a second retry while issuing: %v", err)
	}
	cert.Status, cert.UpdatedAt = models.CertStatusFailed, time.Now().Add(-2*externalRetryAfter)
	if s.ReconcileExternal(ctx); f.requests != 2 {
		t.Fatal("a failed issuance was not retried after the hour")
	}

	if _, err := s.PushExternalDomain(ctx, ExternalDomainPush{Domain: "fra2.miabi.app"}); err != nil {
		t.Fatal(err)
	}
	if f.cluster.ExternalBaseDomain != "fra2.miabi.app" || f.cluster.ExternalCertificateID != nil || f.domains["fra2.miabi.app"] == nil {
		t.Fatalf("domain change: %+v", f.cluster)
	}
	if p, _ := providers.Provider(sys.ID, p.ID); p == nil {
		t.Fatal("the stored token was lost on a domain-only push")
	}
}

func TestExternalCertName(t *testing.T) {
	if got := externalCertName("fra1.miabi.app"); got != "external-fra1-miabi-app" {
		t.Fatal(got)
	}
	long := externalCertName("a-very-long-instance-slug-name.with-a-long-apps-zone.example.com")
	if len(long) > 63 || long[len(long)-1] == '-' {
		t.Fatalf("long name: %q", long)
	}
}
