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
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/miabi-io/miabi/internal/models"
)

var (
	ErrGitRepoMismatch       = errors.New("git_repo does not match the selected repository's URL; choose the repository or type its URL, not both")
	ErrGitRepositoryNotFound = errors.New("the selected git repository does not exist in this workspace")
	ErrInvalidBuildOptions   = errors.New("invalid build options")
)

// GitRepositories is the workspace store that owns every git app's URL and credential.
type GitRepositories interface {
	FindOrCreateByURL(workspaceID uint, rawURL, createdFor string) (*models.GitRepository, bool, error)
	Lookup(workspaceID, id uint) (*models.GitRepository, error)
}

func (s *Service) SetGitRepositories(g GitRepositories) { s.gitRepos = g }

// resolveGitRepository reports whether it created a repository; prev is nil on create.
func (s *Service) resolveGitRepository(app, prev *models.Application) (*models.GitRepository, bool, error) {
	if app.SourceType != models.AppSourceGit || s.gitRepos == nil {
		return nil, false, nil
	}
	raw := strings.TrimSpace(app.GitRepo)
	_, _, password := models.StripGitCredentials(raw)
	// Same repository id but a retyped URL means the user pointed the app elsewhere.
	if prev != nil && app.GitRepositoryID != nil && prev.GitRepositoryID != nil && *app.GitRepositoryID == *prev.GitRepositoryID &&
		raw != "" && models.GitURLKey(raw) != models.GitURLKey(prev.GitRepo) {
		app.GitRepositoryID = nil
	}
	if app.GitRepositoryID != nil {
		g, err := s.gitRepos.Lookup(app.WorkspaceID, *app.GitRepositoryID)
		if err != nil {
			return nil, false, ErrGitRepositoryNotFound
		}
		if raw != "" && models.GitURLKey(raw) != models.GitURLKey(g.URL) {
			return nil, false, ErrGitRepoMismatch
		}
		// A pasted token still has to reach the repository's credential.
		if password == "" {
			app.GitRepo = g.URL
			return g, false, nil
		}
	}
	if raw == "" {
		return nil, false, ErrGitRepoRequired
	}
	g, created, err := s.gitRepos.FindOrCreateByURL(app.WorkspaceID, raw, app.Name)
	if err != nil {
		return nil, false, err
	}
	app.GitRepositoryID, app.GitRepo = &g.ID, g.URL
	return g, created, nil
}

var buildTargetRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// validateBuildOptions mirrors the runner's own checks so a bad path fails on save, not minutes into a build.
func validateBuildOptions(app *models.Application) error {
	hasOptions := app.SourcePath != "" || app.Dockerfile != "" || app.BuildTarget != "" || len(app.BuildArgs) > 0
	if app.SourceType != models.AppSourceGit {
		if hasOptions {
			return ErrBuildConfigOnImage
		}
		return nil
	}
	if err := relativeBuildPath("source path", app.SourcePath); err != nil {
		return err
	}
	if err := relativeBuildPath("dockerfile", app.Dockerfile); err != nil {
		return err
	}
	if app.BuildTarget != "" && !buildTargetRe.MatchString(app.BuildTarget) {
		return fmt.Errorf("%w: build target %q is not a valid stage name", ErrInvalidBuildOptions, app.BuildTarget)
	}
	for k := range app.BuildArgs {
		if !validArgName(k) {
			return fmt.Errorf("%w: build arg %q is not a valid Dockerfile ARG (letters, digits and underscore; not starting with a digit)", ErrInvalidBuildOptions, k)
		}
	}
	if app.BuildMethod == models.BuildBuildpack && (app.Dockerfile != "" || app.BuildTarget != "" || len(app.BuildArgs) > 0) {
		return fmt.Errorf("%w: dockerfile, build target and build args apply to Dockerfile builds, not buildpack", ErrInvalidBuildOptions)
	}
	for k, v := range app.BuildEnv {
		if strings.Contains(v, "${{") {
			return fmt.Errorf("%w: buildpack env %q references a secret; pack has no secret mount, so it would be stored in the image — use a Dockerfile build arg instead", ErrInvalidBuildOptions, k)
		}
	}
	return nil
}

func relativeBuildPath(field, p string) error {
	if p == "" {
		return nil
	}
	if strings.HasPrefix(p, "/") || strings.Contains(p, `\`) {
		return fmt.Errorf("%w: %s %q must be relative to the repository root", ErrInvalidBuildOptions, field, p)
	}
	clean := path.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("%w: %s %q must stay inside the repository", ErrInvalidBuildOptions, field, p)
	}
	return nil
}

func validArgName(k string) bool {
	if k == "" {
		return false
	}
	for i, r := range k {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_':
		case r >= '0' && r <= '9':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// cleanBuildPath stores "." and "./x/" as "" and "x", so an unchanged path never reads as a change.
func cleanBuildPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	c := path.Clean(p)
	if c == "." {
		return ""
	}
	return c
}
