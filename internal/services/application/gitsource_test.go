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

package application

import (
	"errors"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

type fakeRepos struct {
	byID    map[uint]*models.GitRepository
	created []string
	lastURL string
}

func (f *fakeRepos) Lookup(_ uint, id uint) (*models.GitRepository, error) {
	if g, ok := f.byID[id]; ok {
		return g, nil
	}
	return nil, errors.New("not found")
}

func (f *fakeRepos) FindOrCreateByURL(_ uint, raw, createdFor string) (*models.GitRepository, bool, error) {
	f.lastURL = raw
	clean, _, _ := models.StripGitCredentials(raw)
	for _, g := range f.byID {
		if models.GitURLKey(g.URL) == models.GitURLKey(clean) {
			return g, false, nil
		}
	}
	id := uint(len(f.byID) + 1)
	g := &models.GitRepository{ID: id, Name: models.GitURLName(clean), URL: clean + ".git"}
	f.byID[id] = g
	f.created = append(f.created, createdFor)
	return g, true, nil
}

func newResolver() (*Service, *fakeRepos) {
	f := &fakeRepos{byID: map[uint]*models.GitRepository{
		1: {ID: 1, Name: "acme-web", URL: "https://github.com/acme/web.git"},
	}}
	return &Service{gitRepos: f}, f
}

func ptr(u uint) *uint { return &u }

func TestResolveGitRepositoryByURL(t *testing.T) {
	s, f := newResolver()
	app := &models.Application{Name: "web", SourceType: models.AppSourceGit, GitRepo: "https://github.com/acme/web"}
	g, created, err := s.resolveGitRepository(app, nil)
	if err != nil || created || g.ID != 1 || *app.GitRepositoryID != 1 || app.GitRepo != "https://github.com/acme/web.git" {
		t.Fatalf("g=%v created=%v err=%v app=%+v", g, created, err, app)
	}

	app = &models.Application{Name: "api", SourceType: models.AppSourceGit, GitRepo: "https://github.com/acme/api"}
	if _, created, err := s.resolveGitRepository(app, nil); err != nil || !created || len(f.created) != 1 || f.created[0] != "api" {
		t.Fatalf("created=%v err=%v %v", created, err, f.created)
	}
}

func TestResolveGitRepositoryBySelection(t *testing.T) {
	s, _ := newResolver()
	app := &models.Application{SourceType: models.AppSourceGit, GitRepositoryID: ptr(1)}
	if _, _, err := s.resolveGitRepository(app, nil); err != nil || app.GitRepo != "https://github.com/acme/web.git" {
		t.Fatalf("err=%v url=%q", err, app.GitRepo)
	}

	app = &models.Application{SourceType: models.AppSourceGit, GitRepositoryID: ptr(1), GitRepo: "https://github.com/acme/other"}
	if _, _, err := s.resolveGitRepository(app, nil); !errors.Is(err, ErrGitRepoMismatch) {
		t.Errorf("err = %v, want ErrGitRepoMismatch", err)
	}

	app = &models.Application{SourceType: models.AppSourceGit, GitRepositoryID: ptr(9)}
	if _, _, err := s.resolveGitRepository(app, nil); !errors.Is(err, ErrGitRepositoryNotFound) {
		t.Errorf("err = %v, want ErrGitRepositoryNotFound", err)
	}
}

func TestResolveGitRepositoryFollowsARetypedURL(t *testing.T) {
	s, _ := newResolver()
	prev := &models.Application{SourceType: models.AppSourceGit, GitRepositoryID: ptr(1), GitRepo: "https://github.com/acme/web.git"}
	app := &models.Application{Name: "web", SourceType: models.AppSourceGit, GitRepositoryID: ptr(1), GitRepo: "https://github.com/acme/web-v2"}
	g, created, err := s.resolveGitRepository(app, prev)
	if err != nil || !created || g.ID == 1 || *app.GitRepositoryID != g.ID {
		t.Fatalf("g=%+v created=%v err=%v", g, created, err)
	}
}

func TestResolveGitRepositoryKeepsAPastedToken(t *testing.T) {
	s, f := newResolver()
	app := &models.Application{SourceType: models.AppSourceGit, GitRepositoryID: ptr(1), GitRepo: "https://bot:tok@github.com/acme/web"}
	if _, _, err := s.resolveGitRepository(app, nil); err != nil {
		t.Fatal(err)
	}
	if f.lastURL != "https://bot:tok@github.com/acme/web" {
		t.Errorf("the token never reached the repository: %q", f.lastURL)
	}
	if app.GitRepo != "https://github.com/acme/web.git" {
		t.Errorf("the app kept a URL with a token: %q", app.GitRepo)
	}
}

func TestResolveGitRepositoryIgnoresImageApps(t *testing.T) {
	s, f := newResolver()
	if _, _, err := s.resolveGitRepository(&models.Application{SourceType: models.AppSourceImage}, nil); err != nil || len(f.created) != 0 {
		t.Fatalf("err=%v created=%v", err, f.created)
	}
}

func TestValidateBuildOptions(t *testing.T) {
	git := func(mut func(*models.Application)) *models.Application {
		a := &models.Application{SourceType: models.AppSourceGit, BuildMethod: models.BuildAuto}
		mut(a)
		return a
	}
	ok := []*models.Application{
		git(func(a *models.Application) {}),
		git(func(a *models.Application) {
			a.SourcePath, a.Dockerfile, a.BuildTarget = "services/web", "deploy/Dockerfile", "runtime"
			a.BuildArgs = map[string]string{"GO_VERSION": "1.26", "TOKEN": "${{ secrets.t }}"}
		}),
		git(func(a *models.Application) { a.BuildMethod, a.SourcePath = models.BuildBuildpack, "api" }),
	}
	for i, a := range ok {
		if err := validateBuildOptions(a); err != nil {
			t.Errorf("ok[%d]: %v", i, err)
		}
	}
	bad := map[string]*models.Application{
		"absolute path":        git(func(a *models.Application) { a.SourcePath = "/etc" }),
		"escaping dockerfile":  git(func(a *models.Application) { a.Dockerfile = "../x" }),
		"bad target":           git(func(a *models.Application) { a.BuildTarget = "a b" }),
		"bad arg":              git(func(a *models.Application) { a.BuildArgs = map[string]string{"1X": "y"} }),
		"target on buildpack":  git(func(a *models.Application) { a.BuildMethod, a.BuildTarget = models.BuildBuildpack, "x" }),
		"secret in pack env":   git(func(a *models.Application) { a.BuildEnv = map[string]string{"T": "${{ secrets.t }}"} }),
		"options on image app": {SourceType: models.AppSourceImage, SourcePath: "x"},
	}
	for name, a := range bad {
		if err := validateBuildOptions(a); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if got := cleanBuildPath("./services/web/"); got != "services/web" {
		t.Errorf("cleanBuildPath = %q", got)
	}
	if got := cleanBuildPath("."); got != "" {
		t.Errorf("cleanBuildPath(.) = %q", got)
	}
}
