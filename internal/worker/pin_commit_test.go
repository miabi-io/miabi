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

package worker

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/eventbus"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func commitFile(t *testing.T, repo *gogit.Repository, dir, content string) plumbing.Hash {
	t.Helper()
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := wt.Add("README"); err != nil {
		t.Fatal(err)
	}
	sig := &object.Signature{Name: "test", Email: "test@example.com", When: time.Now()}
	h, err := wt.Commit(content, &gogit.CommitOptions{Author: sig})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestPinCommitResolvesTheAppsRef(t *testing.T) {
	dir := t.TempDir()
	repo, err := gogit.PlainInitWithOptions(dir, &gogit.PlainInitOptions{
		InitOptions: gogit.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")},
	})
	if err != nil {
		t.Fatal(err)
	}
	mainSHA := commitFile(t, repo, dir, "main")
	wt, _ := repo.Worktree()
	if err := wt.Checkout(&gogit.CheckoutOptions{Branch: plumbing.NewBranchReferenceName("dev"), Create: true}); err != nil {
		t.Fatal(err)
	}
	devSHA := commitFile(t, repo, dir, "dev")
	if err := wt.Checkout(&gogit.CheckoutOptions{Branch: plumbing.NewBranchReferenceName("main")}); err != nil {
		t.Fatal(err)
	}

	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Deployment{}); err != nil {
		t.Fatal(err)
	}
	h := &DeployHandler{runtimeBuilder: &runtimeBuilder{}, deployments: repositories.NewDeploymentRepository(db), bus: eventbus.New()}

	cases := []struct {
		ref, want string
	}{
		{"dev", devSHA.String()},
		{"main", mainSHA.String()},
		{"", mainSHA.String()},
	}
	for i, c := range cases {
		dep := &models.Deployment{ID: uint(i + 1), Number: i + 1, ApplicationID: 1}
		if err := db.Create(dep).Error; err != nil {
			t.Fatal(err)
		}
		app := &models.Application{ID: 1, GitRepo: dir, GitRef: c.ref}
		if err := h.pinCommit(t.Context(), app, dep); err != nil {
			t.Fatalf("ref %q: %v", c.ref, err)
		}
		if dep.Commit != c.want {
			t.Errorf("ref %q: commit = %s, want %s", c.ref, dep.Commit, c.want)
		}
		var stored models.Deployment
		db.First(&stored, dep.ID)
		if stored.Commit != c.want {
			t.Errorf("ref %q: stored commit = %q, want %s", c.ref, stored.Commit, c.want)
		}
	}

	kept := &models.Deployment{ID: 10, Number: 10, ApplicationID: 1, Commit: mainSHA.String()}
	if err := h.pinCommit(t.Context(), &models.Application{ID: 1, GitRepo: dir, GitRef: "dev"}, kept); err != nil || kept.Commit != mainSHA.String() {
		t.Errorf("a commit already set must be kept: got %s, %v", kept.Commit, err)
	}

	missing := &models.Deployment{ID: 11, Number: 11, ApplicationID: 1}
	db.Create(missing)
	if err := h.pinCommit(t.Context(), &models.Application{ID: 1, GitRepo: dir, GitRef: "nope"}, missing); err == nil {
		t.Error("an unknown ref must fail the deploy instead of building the default branch")
	}
}
