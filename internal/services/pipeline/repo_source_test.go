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

package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/miabi-io/miabi/internal/services/gitrepo"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

func pushSpec(branch string) string {
	return "apiVersion: miabi.io/v1\nkind: Pipeline\nmetadata:\n  name: from-repo\non:\n  push:\n    branches: [" + branch +
		"]\nsteps:\n  - name: hi\n    image: alpine\n    run: echo hi\n"
}

// Returns the repo dir and a func that commits a new .miabi/pipelines.yml on main.
func newPipelineRepo(t *testing.T) (string, func(spec string)) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "app.git")
	repo, err := gogit.PlainInitWithOptions(dir, &gogit.PlainInitOptions{
		InitOptions: gogit.InitOptions{DefaultBranch: plumbing.Main},
	})
	if err != nil {
		t.Fatal(err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".miabi"), 0o755); err != nil {
		t.Fatal(err)
	}
	commit := func(spec string) {
		if err := os.WriteFile(filepath.Join(dir, ".miabi", "pipelines.yml"), []byte(spec), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := wt.Add(".miabi/pipelines.yml"); err != nil {
			t.Fatal(err)
		}
		if _, err := wt.Commit("spec", &gogit.CommitOptions{
			Author: &object.Signature{Name: "t", Email: "t@example.com", When: time.Unix(1700000000, 0)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	commit(pushSpec("main"))
	return dir, commit
}

func repoSourceService(t *testing.T, url string) *Service {
	t.Helper()
	s, db := scopeTestService(t)
	if err := db.Exec("CREATE TABLE git_repositories (id integer primary key, workspace_id integer, name text, display_name text, " +
		"url text, auth_type text, username text, secret text, secret_ref text, created_at datetime, updated_at datetime)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO git_repositories (id, workspace_id, name, url, auth_type, secret) VALUES (7, 1, 'web', ?, 'public', '')", url).Error; err != nil {
		t.Fatal(err)
	}
	s.SetGitRepos(gitrepo.NewService(repositories.NewGitRepoRepository(db)))
	return s
}

func TestCreateFromRepositoryMirrorsTheFileAndPinsTheDefaultBranch(t *testing.T) {
	dir, _ := newPipelineRepo(t)
	s := repoSourceService(t, dir)
	enabled := true

	p, err := s.CreateFromRepository(context.Background(), 1, Input{Name: "web", GitRepositoryID: uptr(7), Enabled: &enabled})
	if err != nil {
		t.Fatal(err)
	}
	if !p.IsRepoOwned() || p.SourcePath != ".miabi/pipelines.yml" || p.Spec != pushSpec("main") {
		t.Fatalf("got source=%q path=%q spec=%q", p.Source, p.SourcePath, p.Spec)
	}
	if p.Branch != "main" || p.SourceRef != "main" || p.SourceCommit == "" {
		t.Fatalf("got branch=%q ref=%q commit=%q, want main/main/<sha>", p.Branch, p.SourceRef, p.SourceCommit)
	}
}

func TestCreateFromRepositoryHonoursTheKillSwitch(t *testing.T) {
	dir, _ := newPipelineRepo(t)
	s := repoSourceService(t, dir)
	s.SetRepoPipelinesEnabled(func() bool { return false })

	_, err := s.CreateFromRepository(context.Background(), 1, Input{Name: "web", GitRepositoryID: uptr(7)})
	if !errors.Is(err, ErrRepoPipelinesDisabled) {
		t.Fatalf("err = %v, want ErrRepoPipelinesDisabled", err)
	}
}

func TestCreateFromRepositoryReportsABadBranchAsUnreadable(t *testing.T) {
	dir, _ := newPipelineRepo(t)
	s := repoSourceService(t, dir)

	_, err := s.CreateFromRepository(context.Background(), 1, Input{Name: "web", GitRepositoryID: uptr(7), Branch: "gone"})
	if !errors.Is(err, ErrRepositoryUnreadable) {
		t.Fatalf("err = %v, want ErrRepositoryUnreadable", err)
	}
}

func TestPushToTheTrackedBranchSyncsBeforeMatchingTheTrigger(t *testing.T) {
	dir, commit := newPipelineRepo(t)
	s := repoSourceService(t, dir)
	enabled := true
	p, err := s.CreateFromRepository(context.Background(), 1, Input{Name: "web", GitRepositoryID: uptr(7), Enabled: &enabled})
	if err != nil {
		t.Fatal(err)
	}

	// The new file stops firing on main, so the push is judged by it and creates no run.
	commit(pushSpec("release"))
	body := []byte(`{"ref":"refs/heads/main"}`)
	_, fired, err := s.TriggerPush(1, p.ID, p.WebhookSecret, body)
	if err != nil {
		t.Fatal(err)
	}
	if fired {
		t.Fatal("push fired on the stale stored filter")
	}
	got, err := s.Get(1, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Spec != pushSpec("release") {
		t.Fatalf("stored spec not re-synced:\n%s", got.Spec)
	}
}

func TestPushToAnotherBranchLeavesTheStoredSpec(t *testing.T) {
	dir, commit := newPipelineRepo(t)
	s := repoSourceService(t, dir)
	enabled := true
	p, err := s.CreateFromRepository(context.Background(), 1, Input{Name: "web", GitRepositoryID: uptr(7), Enabled: &enabled})
	if err != nil {
		t.Fatal(err)
	}

	commit(pushSpec("release"))
	if _, fired, err := s.TriggerPush(1, p.ID, p.WebhookSecret, []byte(`{"ref":"refs/heads/feature"}`)); err != nil || fired {
		t.Fatalf("fired=%v err=%v, want ignored", fired, err)
	}
	got, err := s.Get(1, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Spec != pushSpec("main") {
		t.Fatalf("a feature-branch push rewrote the spec:\n%s", got.Spec)
	}
}
