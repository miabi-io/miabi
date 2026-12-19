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

package gitrepo

import (
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/crypto"
)

func TestFindOrCreateByURLReusesAMatchingRepository(t *testing.T) {
	svc, db := newUpdateService(t)

	g, created, err := svc.FindOrCreateByURL(1, "https://GitHub.com/acme/api.git/", "web")
	if err != nil {
		t.Fatal(err)
	}
	if created || g.ID != 1 {
		t.Fatalf("got repo %d created=%v, want the existing acme-api", g.ID, created)
	}
	var n int64
	db.Model(&gitRepoRow{}).Count(&n)
	if n != 2 {
		t.Errorf("rows = %d, want 2: nothing should be created", n)
	}
}

func TestFindOrCreateByURLCreatesAMarkedRepository(t *testing.T) {
	svc, _ := newUpdateService(t)

	g, created, err := svc.FindOrCreateByURL(1, "https://github.com/miabi-io/guestbook", "web")
	if err != nil {
		t.Fatal(err)
	}
	if !created || g.Name != "miabi-io-guestbook" || g.DisplayName != "miabi-io/guestbook" {
		t.Fatalf("got %+v created=%v", g, created)
	}
	if g.Metadata[models.MetaManagedBy] != models.ManagedByApplication || g.Metadata[models.MetaCreatedFor] != "web" {
		t.Errorf("metadata = %v", g.Metadata)
	}
	if g.AuthType != models.GitAuthToken || g.HasSecret {
		t.Errorf("auth = %s has_secret = %v, want token with no secret yet", g.AuthType, g.HasSecret)
	}

	// Same URL in another workspace is another repository; a clashing name gets a suffix.
	if _, _, err := svc.FindOrCreateByURL(2, "https://github.com/miabi-io/guestbook", "web"); err != nil {
		t.Fatal(err)
	}
	other, created, err := svc.FindOrCreateByURL(1, "https://gitlab.com/miabi-io/guestbook", "api")
	if err != nil || !created {
		t.Fatalf("err=%v created=%v", err, created)
	}
	if other.Name != "miabi-io-guestbook-2" {
		t.Errorf("name = %q, want miabi-io-guestbook-2", other.Name)
	}
}

func TestFindOrCreateByURLMovesAnEmbeddedTokenIntoTheSecret(t *testing.T) {
	svc, db := newUpdateService(t)

	g, _, err := svc.FindOrCreateByURL(1, "https://bot:ghp_secret@github.com/acme/private.git", "web")
	if err != nil {
		t.Fatal(err)
	}
	var row gitRepoRow
	if err := db.First(&row, g.ID).Error; err != nil {
		t.Fatal(err)
	}
	if row.URL != "https://github.com/acme/private.git" || row.Username != "bot" {
		t.Errorf("row = %+v", row)
	}
	if plain, err := crypto.Decrypt(row.Secret); err != nil || plain != "ghp_secret" {
		t.Errorf("secret = %q, %v", plain, err)
	}

	// An existing repository without a credential takes the pasted one.
	g, created, err := svc.FindOrCreateByURL(1, "https://x-access-token:tok2@github.com/acme/web", "web2")
	if err != nil || created || g.ID != 2 {
		t.Fatalf("got %d created=%v err=%v", g.ID, created, err)
	}
	var existing gitRepoRow
	if err := db.First(&existing, 2).Error; err != nil {
		t.Fatal(err)
	}
	if plain, _ := crypto.Decrypt(existing.Secret); plain != "tok2" || existing.AuthType != string(models.GitAuthToken) {
		t.Errorf("existing repo not given the token: %+v", existing)
	}
}

func TestFindOrCreateByURLMarksSSHRepositories(t *testing.T) {
	svc, _ := newUpdateService(t)
	g, _, err := svc.FindOrCreateByURL(1, "git@github.com:acme/infra.git", "web")
	if err != nil {
		t.Fatal(err)
	}
	if g.AuthType != models.GitAuthSSH {
		t.Errorf("auth = %s, want ssh", g.AuthType)
	}
}
