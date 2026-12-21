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

package domain

import (
	"context"
	"errors"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type fakeCerts map[uint]*models.Certificate

func (f fakeCerts) Get(_, id uint) (*models.Certificate, error) {
	if c, ok := f[id]; ok {
		return c, nil
	}
	return nil, errors.New("not found")
}

func (f fakeCerts) List(uint) ([]models.Certificate, error) {
	out := make([]models.Certificate, 0, len(f))
	for _, c := range f {
		out = append(out, *c)
	}
	return out, nil
}

type countingResync struct{ n int }

func (c *countingResync) SyncWorkspaceProxy(context.Context, uint) error {
	c.n++
	return nil
}

func TestDomainCertificate(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Domain{}); err != nil {
		t.Fatal(err)
	}
	s := NewService(repositories.NewDomainRepository(db))
	resync := &countingResync{}
	s.SetProxyResyncer(resync)
	s.SetCertificates(fakeCerts{
		1: {ID: 1, WorkspaceID: 1, Name: "wild", DNSNames: []string{"*.shop.example.com"}},
		2: {ID: 2, WorkspaceID: 1, Name: "issuing", RequestedNames: []string{"api.shop.example.com"}},
		3: {ID: 3, WorkspaceID: 1, Name: "elsewhere", DNSNames: []string{"example.org"}},
		4: {ID: 4, WorkspaceID: 2, Name: "foreign", DNSNames: []string{"shop.example.com"}},
	})
	d, err := s.Create(1, Input{Name: "shop.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if _, err := s.SetCertificate(ctx, 1, d.ID, ptr(3)); !errors.Is(err, ErrCertificateMismatch) {
		t.Errorf("a certificate for other names = %v", err)
	}
	if _, err := s.SetCertificate(ctx, 1, d.ID, ptr(4)); !errors.Is(err, ErrCertificateNotFound) {
		t.Errorf("another workspace's certificate = %v", err)
	}
	got, err := s.SetCertificate(ctx, 1, d.ID, ptr(2))
	if err != nil {
		t.Fatalf("a managed certificate still issuing can be attached: %v", err)
	}
	if got.TLSMode != models.DomainTLSCustom || got.CertificateName != "issuing" || resync.n != 1 {
		t.Errorf("attach: mode %s, name %q, resyncs %d", got.TLSMode, got.CertificateName, resync.n)
	}
	if _, err := s.SetCertificate(ctx, 1, d.ID, ptr(2)); err != nil || resync.n != 1 {
		t.Errorf("re-attaching the same certificate must not resync: %v, %d", err, resync.n)
	}
	if _, err := s.SetCertificate(ctx, 1, d.ID, ptr(1)); err != nil {
		t.Fatal(err)
	}

	got, err = s.Update(1, d.ID, Input{TLSMode: models.DomainTLSCustom, Wildcard: true})
	if err != nil || got.CertificateID == nil {
		t.Fatalf("an edit that names no certificate keeps the link: %v, %+v", err, got)
	}
	n := resync.n
	got, err = s.Update(1, d.ID, Input{TLSMode: models.DomainTLSACME})
	if err != nil || got.CertificateID != nil || resync.n != n+1 {
		t.Fatalf("switching to acme detaches and resyncs: %v, %+v, resyncs %d", err, got, resync.n-n)
	}
	list, _ := s.List(1)
	if list[0].CertificateID != nil {
		t.Error("detach was not stored")
	}
}

func TestIssuableHook(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Domain{}); err != nil {
		t.Fatal(err)
	}
	s := NewService(repositories.NewDomainRepository(db))
	var ready []string
	s.SetOnIssuable(func(_ uint, name string) { ready = append(ready, name) })
	d, _ := s.Create(1, Input{Name: "shop.example.com"})
	d.DNSProviderID = ptr(7)
	_ = s.repo.Update(d)
	if _, err := s.ForceVerify(context.Background(), 1, d.ID); err != nil {
		t.Fatal(err)
	}
	if len(ready) != 1 || ready[0] != "shop.example.com" {
		t.Fatalf("verifying a provider-connected domain = %v", ready)
	}
	other, _ := s.Create(1, Input{Name: "plain.io"})
	if _, err := s.ForceVerify(context.Background(), 1, other.ID); err != nil {
		t.Fatal(err)
	}
	if len(ready) != 1 {
		t.Errorf("a domain without a provider cannot issue: %v", ready)
	}
}

func ptr(v uint) *uint { return &v }
