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
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestUpdateWildcardRespectsClaims(t *testing.T) {
	dsn := os.Getenv("MIABI_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set MIABI_TEST_POSTGRES_DSN to run the wildcard claim test")
	}
	schema := fmt.Sprintf("t_domain_wildcard_%d", time.Now().UnixNano())
	root, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec("DROP SCHEMA " + schema + " CASCADE") })
	db, err := gorm.Open(postgres.Open(dsn+" search_path="+schema), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.User{}, &models.Plan{}, &models.Workspace{}, &models.DNSProvider{}, &models.Domain{}); err != nil {
		t.Fatal(err)
	}
	owner := models.User{Email: "jane@acme.test", Name: "Jane"}
	db.Create(&owner)
	wsA := models.Workspace{Name: "acme", OwnerID: owner.ID}
	wsB := models.Workspace{Name: "globex", OwnerID: owner.ID}
	for _, ws := range []*models.Workspace{&wsA, &wsB} {
		if err := db.Create(ws).Error; err != nil {
			t.Fatal(err)
		}
	}
	verified := func(ws uint, name string) models.Domain {
		d := models.Domain{WorkspaceID: ws, Name: name, VerificationToken: "tok-" + name, Verified: true}
		if err := db.Create(&d).Error; err != nil {
			t.Fatal(err)
		}
		return d
	}
	apex := verified(wsA.ID, "example.com")
	verified(wsB.ID, "api.example.com")
	free := verified(wsA.ID, "example.org")
	pending := models.Domain{WorkspaceID: wsA.ID, Name: "example.net", VerificationToken: "tok-net"}
	db.Create(&pending)
	verified(wsB.ID, "api.example.net")

	s := NewService(repositories.NewDomainRepository(db))

	if _, err := s.Update(wsA.ID, apex.ID, Input{Name: apex.Name, Wildcard: true}); !errors.Is(err, ErrDomainClaimed) {
		t.Fatalf("reserving subdomains over one verified elsewhere: got %v, want ErrDomainClaimed", err)
	}
	var stored models.Domain
	db.First(&stored, apex.ID)
	if stored.Wildcard {
		t.Fatal("a refused reservation must not be saved")
	}

	if d, err := s.Update(wsA.ID, free.ID, Input{Name: free.Name, Wildcard: true}); err != nil || !d.Wildcard {
		t.Fatalf("reserving with no overlap: %+v %v", d, err)
	}
	if d, err := s.Update(wsA.ID, free.ID, Input{Name: free.Name, Wildcard: true}); err != nil || !d.Wildcard {
		t.Fatalf("keeping an existing reservation is not re-checked: %+v %v", d, err)
	}

	// An unverified domain is checked when it verifies, not on save.
	if d, err := s.Update(wsA.ID, pending.ID, Input{Name: pending.Name, Wildcard: true}); err != nil || !d.Wildcard {
		t.Fatalf("reserving on an unverified domain: %+v %v", d, err)
	}
}
