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
	"errors"
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

type stubVault map[string]string

func (v stubVault) ResolveAll(_ uint, env []string) ([]string, error) {
	out := make([]string, len(env))
	for i, e := range env {
		for name, val := range v {
			e = strings.ReplaceAll(e, "${{ secrets."+name+" }}", val)
		}
		if strings.Contains(e, "${{") {
			return nil, errors.New("secret not defined")
		}
		out[i] = e
	}
	return out, nil
}
func (stubVault) CredentialSecret(uint, string, string) (string, error) { return "", nil }
func (stubVault) ValueByName(uint, string) (string, bool)               { return "", false }

func TestBuildConfigCarriesSourcePathAndDockerOptions(t *testing.T) {
	h := &DeployHandler{runtimeBuilder: &runtimeBuilder{secrets: stubVault{"npm-token": "tok"}}}
	app := &models.Application{
		WorkspaceID: 1, BuildMethod: models.BuildDockerfile, GitRef: "main",
		SourcePath: "services/web", Dockerfile: "deploy/Dockerfile", BuildTarget: "runtime",
		BuildArgs: map[string]string{"GO_VERSION": "1.26", "NPM_TOKEN": "${{ secrets.npm-token }}"},
	}
	cfg, secrets, err := h.buildConfigFromApp(app, nil, "reg.example.com/ws_1/web")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Context != "services/web" || cfg.Dockerfile != "services/web/deploy/Dockerfile" || cfg.Target != "runtime" {
		t.Errorf("cfg = %+v", cfg)
	}
	if cfg.BuildArgs["GO_VERSION"] != "1.26" || cfg.BuildArgs["NPM_TOKEN"] != "" {
		t.Errorf("build args = %v: a secret must never be a build arg", cfg.BuildArgs)
	}
	if cfg.BuildSecrets["NPM_TOKEN"] != "tok" || len(secrets) != 1 || secrets[0] != "tok" {
		t.Errorf("secrets = %v / %v", cfg.BuildSecrets, secrets)
	}
}

func TestBuildConfigDefaultsTheDockerfileUnderTheSourcePath(t *testing.T) {
	h := &DeployHandler{runtimeBuilder: &runtimeBuilder{}}
	cfg, _, err := h.buildConfigFromApp(&models.Application{SourcePath: "api"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Context != "api" || cfg.Dockerfile != "api/Dockerfile" {
		t.Errorf("cfg = %+v", cfg)
	}
	cfg, _, _ = h.buildConfigFromApp(&models.Application{}, nil, "")
	if cfg.Context != "" || cfg.Dockerfile != "" {
		t.Errorf("a root build must leave context and dockerfile to the runner: %+v", cfg)
	}
}

func TestBuildConfigFailsOnAnUnknownSecret(t *testing.T) {
	h := &DeployHandler{runtimeBuilder: &runtimeBuilder{secrets: stubVault{}}}
	app := &models.Application{BuildArgs: map[string]string{"TOKEN": "${{ secrets.missing }}"}}
	if _, _, err := h.buildConfigFromApp(app, nil, ""); err == nil {
		t.Fatal("want an error for an undefined secret")
	}
}
