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
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/declarative"
	"github.com/miabi-io/miabi/internal/models"
)

func TestGitAppProjectsItsSourceNotItsBuiltImage(t *testing.T) {
	app := &models.Application{
		Name: "web", SourceType: models.AppSourceGit,
		Image: "registry.example.com/ws1/web", Tag: "sha-9f2c1ab",
		GitRepo: "https://github.com/acme/web", GitRef: "main",
		BuildMethod: models.BuildBuildpack, Builder: "paketobuildpacks/builder-jammy-base",
	}
	r := appResource(app, nil, nil, nil, nil, nil)
	spec := r.Application
	if spec.Image != "" || spec.Tag != "" {
		t.Errorf("the built image leaked into the manifest: %q:%q", spec.Image, spec.Tag)
	}
	if spec.Source == nil || spec.Source.Git != "https://github.com/acme/web" || spec.Source.Ref != "main" {
		t.Fatalf("source = %+v", spec.Source)
	}
	if spec.Source.BuildMethod() != "buildpack" || spec.Source.Builder() == "" {
		t.Errorf("build config lost: %+v", spec.Source.Build)
	}
	b, err := declarative.Marshal(setOf(r))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "source:") || strings.Contains(string(b), "sha-9f2c1ab") {
		t.Errorf("rendered bundle is wrong:\n%s", b)
	}
	// Exports write only the current spelling, so a GitOps round trip converges.
	if strings.Contains(string(b), "buildMethod") || !strings.Contains(string(b), "buildpack:") {
		t.Errorf("export used the deprecated flat fields:\n%s", b)
	}
}

func TestGitAppExportsPathAndDockerfileOptions(t *testing.T) {
	app := &models.Application{
		Name: "web", SourceType: models.AppSourceGit, GitRepo: "https://github.com/acme/mono", GitRef: "main",
		SourcePath: "services/web", Dockerfile: "deploy/Dockerfile", BuildTarget: "runtime",
		BuildArgs: map[string]string{"NPM_TOKEN": "${{ secrets.npm }}"},
	}
	src := appResource(app, nil, nil, nil, nil, nil).Application.Source
	if src.Path != "services/web" || src.DockerfileFile() != "deploy/Dockerfile" || src.BuildTarget() != "runtime" ||
		src.BuildArgs()["NPM_TOKEN"] != "${{ secrets.npm }}" {
		t.Errorf("source = %+v / %+v", src, src.Build)
	}
	if src.Build.Buildpack != nil || src.BuildMethod() != "" {
		t.Errorf("an auto build grew a method or buildpack block: %+v", src.Build)
	}
}

func TestExportNamesTheRepositoryNotItsURL(t *testing.T) {
	attached := &declarative.ApplicationSpec{Source: &declarative.SourceSpec{Git: "https://github.com/acme/web.git", Repository: "acme-web", Ref: "main"}}
	trimDefaults(attached, "")
	if attached.Source.Git != "" || attached.Source.Repository != "acme-web" || attached.Source.Ref != "main" {
		t.Errorf("attached source = %+v, want the repository name alone", attached.Source)
	}
	loose := &declarative.ApplicationSpec{Source: &declarative.SourceSpec{Git: "https://github.com/acme/web.git"}}
	trimDefaults(loose, "")
	if loose.Source.Git == "" {
		t.Error("a source with no repository lost its URL")
	}
}

func TestImageAppKeepsItsImage(t *testing.T) {
	app := &models.Application{Name: "web", SourceType: models.AppSourceImage, Image: "nginx", Tag: "1.27"}
	spec := appResource(app, nil, nil, nil, nil, nil).Application
	if spec.Source != nil {
		t.Errorf("an image app grew a source block: %+v", spec.Source)
	}
	if spec.Image != "nginx" || spec.Tag != "1.27" {
		t.Errorf("image = %q:%q", spec.Image, spec.Tag)
	}
}

func setOf(r declarative.Resource) *declarative.ResourceSet {
	s := declarative.NewResourceSet()
	s.Add(r)
	return s
}
