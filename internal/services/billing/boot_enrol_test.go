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
	"fmt"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/auth"
	"github.com/miabi-io/miabi/internal/services/crypto"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestEnrollAtBoot(t *testing.T) {
	dsn := os.Getenv("MIABI_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set MIABI_TEST_POSTGRES_DSN to run the boot enrolment test")
	}
	schema := fmt.Sprintf("t_billing_boot_%d", time.Now().UnixNano())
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
	if err := db.AutoMigrate(&models.User{}, &models.APIKey{}, &models.Setting{}); err != nil {
		t.Fatal(err)
	}
	crypto.Init("enrolment-test-secret-0123456789abcdef")
	keys := auth.NewAPIKeyService(repositories.NewAPIKeyRepository(db))
	s := NewService(db, repositories.NewUserRepository(db), keys, nil, repositories.NewSettingRepository(db),
		EnrolmentInfo{MiabiURL: "https://paas.example.com", InstallID: "mbi_test", Version: "v9.9.9"})
	fake := &fakeConsole{}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	raw := code(srv.URL, "inst-1", "tok")

	res, err := s.EnrollAtBoot(t.Context(), raw)
	if err != nil || res.Connection == nil || !res.Connection.Connected || res.Connection.ConnectedBy != 0 {
		t.Fatalf("first boot: %+v %v", res, err)
	}
	fake.refuse = "ENROLL_ALREADY_USED"
	if res, err := s.EnrollAtBoot(t.Context(), raw); err != nil || res.Skipped != "code already used" {
		t.Fatalf("restart: %+v %v", res, err)
	}

	if err := s.Disconnect(0); err != nil {
		t.Fatal(err)
	}
	if res, err := s.EnrollAtBoot(t.Context(), raw); err != nil || res.Skipped != "code already used" {
		t.Fatalf("a disconnect must not let the same code enrol again: %+v %v", res, err)
	}

	fake.refuse = ""
	other := code(srv.URL, "inst-2", "tok2")
	if _, err := s.Enroll(t.Context(), other, 1); err != nil {
		t.Fatal(err)
	}
	third := code(srv.URL, "inst-3", "tok3")
	if res, err := s.EnrollAtBoot(t.Context(), third); err != nil || res.Connection != nil || res.Skipped == "" {
		t.Fatalf("an existing connection wins: %+v %v", res, err)
	}
	if res, _ := s.EnrollAtBoot(t.Context(), third); res.Skipped != "code already used" {
		t.Fatalf("skipped codes are remembered too: %+v", res)
	}
}
