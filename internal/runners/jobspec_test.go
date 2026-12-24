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

package runners

import (
	"strings"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/runner/proto"
)

func envMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, e := range env {
		if k, v, ok := strings.Cut(e, "="); ok {
			m[k] = v
		}
	}
	return m
}

func TestBuildJobSpec(t *testing.T) {
	app := uint(128)
	in := JobInputs{
		Run:           &models.PipelineRun{ID: 900, Number: 57, WorkspaceID: 42, Commit: "abc123"},
		Pipeline:      "deploy",
		Steps:         []models.PipelineStepRun{{Ordinal: 0, Name: "build", Uses: "build"}, {Ordinal: 1, Name: "deploy", Uses: "deploy"}},
		AppID:         &app,
		AppName:       "web",
		WorkspaceName: "acme-prod",
		Registry:      "registry.example.com",
		Repository:    "registry.example.com/ws-42/web",
		Ref:           "refs/heads/main",
		Branch:        "main",
		Creds:         &JobCredentials{RegistryUser: "miabi-job", RegistryToken: "mb_reg_secret", JobToken: "mb_job_secret"},
		Deadline:      time.Unix(1_900_000_000, 0),
	}
	spec, mask := BuildJobSpec(in)

	if spec.RunID != 900 || spec.WorkspaceID != 42 || len(spec.Steps) != 2 || spec.Steps[1].Uses != "deploy" {
		t.Fatalf("spec core wrong: %+v", spec)
	}
	env := envMap(spec.Env)
	want := map[string]string{
		"MIABI_WORKSPACE_NAME":   "acme-prod",
		"MIABI_WORKSPACE_ID":     "42",
		"MIABI_RUN_ID":           "900",
		"MIABI_RUN_NUMBER":       "57",
		"MIABI_PIPELINE":         "deploy",
		"MIABI_COMMIT":           "abc123",
		"MIABI_WORKDIR":          "/workspace",
		"MIABI_APP_NAME":         "web",
		"MIABI_APP_ID":           "128",
		"MIABI_BRANCH":           "main",
		"MIABI_REGISTRY":         "registry.example.com",
		"MIABI_IMAGE_REPOSITORY": "registry.example.com/ws-42/web",
		"MIABI_REGISTRY_USER":    "miabi-job",
		"MIABI_REGISTRY_TOKEN":   "mb_reg_secret",
		"MIABI_JOB_TOKEN":        "mb_job_secret",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("env[%s] = %q, want %q", k, env[k], v)
		}
	}
	// The secret token values are returned for log redaction.
	if len(mask) != 2 {
		t.Fatalf("mask = %v, want the two token values", mask)
	}
}

// Without a job token (disabled) only the registry secret is present and masked.
func TestBuildJobSpecNoJobToken(t *testing.T) {
	in := JobInputs{
		Run:   &models.PipelineRun{ID: 1, WorkspaceID: 1},
		Creds: &JobCredentials{RegistryUser: "miabi-job", RegistryToken: "mb_reg"},
	}
	spec, mask := BuildJobSpec(in)
	env := envMap(spec.Env)
	if _, ok := env["MIABI_JOB_TOKEN"]; ok {
		t.Error("MIABI_JOB_TOKEN should be absent when no job token minted")
	}
	if len(mask) != 1 || mask[0] != "mb_reg" {
		t.Errorf("mask = %v, want [mb_reg]", mask)
	}
}

func TestBuildJobSpecStepRun(t *testing.T) {
	in := JobInputs{
		Run: &models.PipelineRun{ID: 1, WorkspaceID: 1},
		Steps: []models.PipelineStepRun{
			{Ordinal: 0, Name: "test", Image: "node:20", Run: "npm ci && npm test", ContinueOnError: true},
			{Ordinal: 1, Name: "build", Uses: "build"},
		},
		Creds: &JobCredentials{},
	}
	spec, _ := BuildJobSpec(in)
	got := spec.Steps[0].Run
	want := []string{"sh", "-c", "npm ci && npm test"}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("step[0].Run = %#v, want %#v", got, want)
	}
	if !spec.Steps[0].ContinueOnError {
		t.Error("ContinueOnError should propagate to the job spec")
	}
	if spec.Steps[1].Run != nil {
		t.Errorf("uses step should carry no Run, got %#v", spec.Steps[1].Run)
	}
}

func TestShellCommand(t *testing.T) {
	if got := shellCommand(""); got != nil {
		t.Errorf("empty run: got %#v, want nil", got)
	}
	if got := shellCommand("   "); got != nil {
		t.Errorf("whitespace run: got %#v, want nil", got)
	}
	got := shellCommand("go build ./...")
	if len(got) != 3 || got[0] != "sh" || got[1] != "-c" || got[2] != "go build ./..." {
		t.Errorf("got %#v", got)
	}
}

func TestRedact(t *testing.T) {
	line := "pushing with token mb_reg_secret and mb_job_secret done"
	got := redact(line, []string{"mb_reg_secret", "mb_job_secret", ""})
	if strings.Contains(got, "mb_reg_secret") || strings.Contains(got, "mb_job_secret") {
		t.Errorf("secrets not redacted: %q", got)
	}
	if !strings.Contains(got, "••••") {
		t.Errorf("expected mask marker in %q", got)
	}
}

// Regression: `dockerfile:` was stored but never copied into the wire spec, so builds silently used the root Dockerfile.
func TestBuildJobSpecCarriesDockerfile(t *testing.T) {
	in := JobInputs{
		Run: &models.PipelineRun{ID: 1, WorkspaceID: 1},
		Steps: []models.PipelineStepRun{
			{Ordinal: 0, Name: "build", Uses: "build", Dockerfile: "docker/Dockerfile"},
			{Ordinal: 1, Name: "plain", Uses: "build"},
			{Ordinal: 2, Name: "script", Image: "node:20", Run: "npm test"},
		},
		Creds: &JobCredentials{},
	}
	spec, _ := BuildJobSpec(in)

	if spec.Steps[0].Build == nil {
		t.Fatal("build step carries no BuildConfig — the dockerfile never reaches the runner")
	}
	if got := spec.Steps[0].Build.Dockerfile; got != "docker/Dockerfile" {
		t.Errorf("Dockerfile = %q, want docker/Dockerfile", got)
	}
	// An empty struct would read as configured and skip the runner's auto-detection.
	if spec.Steps[1].Build != nil {
		t.Errorf("unconfigured build step should send no BuildConfig, got %+v", spec.Steps[1].Build)
	}
	if spec.Steps[2].Build != nil {
		t.Errorf("script step should send no BuildConfig, got %+v", spec.Steps[2].Build)
	}
}

func TestBuildJobSpecEnvPrecedence(t *testing.T) {
	spec, _ := BuildJobSpec(JobInputs{
		Run:           &models.PipelineRun{ID: 1, Number: 1, WorkspaceID: 2, Commit: "abc"},
		Pipeline:      "ci",
		WorkspaceName: "acme",
		Env:           map[string]string{"NODE_ENV": "production", "SHARED": "pipeline"},
		Steps: []models.PipelineStepRun{{
			Ordinal: 0, Name: "test", Image: "node:22", Run: "npm test",
			Env: map[string]string{"CI": "true", "SHARED": "step"},
		}},
		Creds: &JobCredentials{RegistryToken: "tok", JobToken: "jt"},
	})

	// Pipeline env lands on the job, after the platform context.
	if idx := indexOfKey(spec.Env, "NODE_ENV"); idx < 0 {
		t.Fatalf("pipeline env missing from the job spec: %v", spec.Env)
	}
	if platform, pipeline := indexOfKey(spec.Env, "MIABI_PIPELINE"), indexOfKey(spec.Env, "NODE_ENV"); platform > pipeline {
		t.Error("pipeline env must come after the platform context")
	}
	// Credentials last, so a pipeline cannot shadow them.
	if creds, pipeline := indexOfKey(spec.Env, "MIABI_JOB_TOKEN"), indexOfKey(spec.Env, "SHARED"); creds < pipeline {
		t.Error("injected credentials must come after pipeline env")
	}
	// The step keeps its own, which the runner applies after the job's.
	step := spec.Steps[0]
	if got := valueForKey(step.Env, "SHARED"); got != "step" {
		t.Errorf("step SHARED = %q, want the step's own value", got)
	}
	if got := valueForKey(step.Env, "CI"); got != "true" {
		t.Errorf("step CI = %q", got)
	}
}

func TestBuildJobSpecEnvIsDeterministic(t *testing.T) {
	in := JobInputs{
		Run: &models.PipelineRun{ID: 1}, Pipeline: "ci",
		Env:   map[string]string{"A": "1", "B": "2", "C": "3", "D": "4"},
		Steps: []models.PipelineStepRun{{Ordinal: 0, Name: "s", Env: map[string]string{"X": "1", "Y": "2"}}},
	}
	first, _ := BuildJobSpec(in)
	for i := 0; i < 20; i++ {
		next, _ := BuildJobSpec(in)
		if strings.Join(next.Env, ",") != strings.Join(first.Env, ",") {
			t.Fatal("job env order varies between builds of the same run")
		}
		if strings.Join(next.Steps[0].Env, ",") != strings.Join(first.Steps[0].Env, ",") {
			t.Fatal("step env order varies between builds of the same run")
		}
	}
}

func indexOfKey(env []string, key string) int {
	for i, e := range env {
		if strings.HasPrefix(e, key+"=") {
			return i
		}
	}
	return -1
}

func valueForKey(env []string, key string) string {
	if i := indexOfKey(env, key); i >= 0 {
		return strings.TrimPrefix(env[i], key+"=")
	}
	return ""
}

func TestBuildJobSpecCarriesNoCache(t *testing.T) {
	in := JobInputs{
		Run: &models.PipelineRun{ID: 1, WorkspaceID: 1},
		Steps: []models.PipelineStepRun{
			{Ordinal: 0, Name: "cold", Uses: "build", NoCache: true},
			{Ordinal: 1, Name: "cold-with-dockerfile", Uses: "build", Dockerfile: "docker/Dockerfile", NoCache: true},
			{Ordinal: 2, Name: "warm", Uses: "build"},
		},
		Creds: &JobCredentials{},
	}
	spec, _ := BuildJobSpec(in)

	if spec.Steps[0].Build == nil || !spec.Steps[0].Build.NoCache {
		t.Fatalf("no-cache never reached the runner: %+v", spec.Steps[0].Build)
	}
	if got := spec.Steps[0].Build.Method; got != "dockerfile" {
		t.Errorf("Method = %q, want dockerfile — a NoCache-only config must keep the nil config's builder", got)
	}
	if b := spec.Steps[1].Build; b == nil || !b.NoCache || b.Dockerfile != "docker/Dockerfile" {
		t.Errorf("dockerfile + no-cache mangled: %+v", b)
	}
	if spec.Steps[1].Build.Method != "" {
		t.Errorf("Method = %q, want empty — an explicit dockerfile keeps auto-detection as before", spec.Steps[1].Build.Method)
	}
	// A cached build with nothing else configured still sends nothing at all.
	if spec.Steps[2].Build != nil {
		t.Errorf("cached, unconfigured build step should send no BuildConfig, got %+v", spec.Steps[2].Build)
	}
}

// A never-built generation forces a cold rebuild on runners whose cache is local with no ref to rotate.
func TestBuildJobSpecCarriesCacheRefs(t *testing.T) {
	in := JobInputs{
		Run:             &models.PipelineRun{ID: 1, WorkspaceID: 1},
		Repository:      "reg.example.com/ws_1/web",
		Branch:          "feat/thing",
		CacheTrunk:      "main",
		CacheGeneration: 2,
		Steps: []models.PipelineStepRun{
			{Ordinal: 0, Name: "build", Uses: "build"},
			{Ordinal: 1, Name: "test", Image: "node:20", Run: "npm test"},
		},
		Creds: &JobCredentials{},
	}
	spec, _ := BuildJobSpec(in)

	b := spec.Steps[0].Build
	if b == nil {
		t.Fatal("build step carries no BuildConfig — the cache refs never reach the runner")
	}
	if b.CacheTo != "reg.example.com/ws_1/web:cache-feat-thing-g2" {
		t.Errorf("CacheTo = %q, want the branch's own ref", b.CacheTo)
	}
	if len(b.CacheFrom) != 2 || b.CacheFrom[1] != "reg.example.com/ws_1/web:cache-main-g2" {
		t.Errorf("CacheFrom = %v, want [own, trunk]", b.CacheFrom)
	}
	if b.NoCache {
		t.Error("a generation already built must not force a cold build")
	}
	// A container step has no build cache, so it carries no config at all.
	if spec.Steps[1].Build != nil {
		t.Errorf("script step should send no BuildConfig, got %+v", spec.Steps[1].Build)
	}

	// An invalidation nothing has rebuilt yet is a cold build wherever it lands.
	in.CacheCold = true
	spec, _ = BuildJobSpec(in)
	if !spec.Steps[0].Build.NoCache {
		t.Error("a bumped generation must force the next build cold")
	}
}

// A run naming platforms needs a runner that reports multi-platform support.
func TestBuildPlatforms(t *testing.T) {
	step := models.PipelineStepRun{Uses: "build", Platforms: []string{"linux/amd64", "linux/arm64"}}
	cfg := buildConfig(&step, JobInputs{})
	if cfg == nil || strings.Join(cfg.Platforms, ",") != "linux/amd64,linux/arm64" {
		t.Fatalf("build config = %+v, want the platforms carried", cfg)
	}
	if cfg.Method != "dockerfile" {
		t.Errorf("method = %q: a config sent for platforms alone must not switch to auto-detection", cfg.Method)
	}
	if got := requiredFeatures([]models.PipelineStepRun{{Uses: "test"}, step}); len(got) != 1 || got[0] != proto.FeatureMultiPlatform {
		t.Errorf("required features = %v", got)
	}
	if got := requiredFeatures([]models.PipelineStepRun{{Uses: "build"}}); got != nil {
		t.Errorf("a single-platform build requires %v", got)
	}
}

// Context and build-args reach the runner, and the run waits for one that honours them.
func TestBuildContextAndArgs(t *testing.T) {
	step := models.PipelineStepRun{Uses: "build", BuildContext: " services/api ", BuildArgs: map[string]string{"APP_ENV": "prod"}}
	cfg := buildConfig(&step, JobInputs{})
	if cfg == nil || cfg.Context != "services/api" || cfg.BuildArgs["APP_ENV"] != "prod" {
		t.Fatalf("build config = %+v, want context and build args carried", cfg)
	}
	if cfg.Method != "dockerfile" {
		t.Errorf("method = %q: a config sent for context or args alone must not switch to auto-detection", cfg.Method)
	}
	if got := requiredRunnerVersion([]models.PipelineStepRun{{Uses: "test"}, step}); got != minBuildInputsVersion {
		t.Errorf("required runner version = %q, want %q", got, minBuildInputsVersion)
	}
	if got := requiredRunnerVersion([]models.PipelineStepRun{{Uses: "build", Dockerfile: "Dockerfile"}}); got != "" {
		t.Errorf("a plain build requires runner %q", got)
	}
}

func TestBuildJobSpecVersionEnv(t *testing.T) {
	run := &models.PipelineRun{ID: 1, Number: 3, Version: "1.5.0-feat-login.2", ImageTag: "v1.5.0-feat-login.2"}
	spec, _ := BuildJobSpec(JobInputs{Run: run})
	env := envMap(spec.Env)
	for k, want := range map[string]string{
		"MIABI_VERSION": "1.5.0-feat-login.2", "MIABI_IMAGE_TAG": "v1.5.0-feat-login.2",
		"MIABI_VERSION_MAJOR": "1", "MIABI_VERSION_MINOR": "5", "MIABI_VERSION_PATCH": "0",
		"MIABI_VERSION_PRERELEASE": "feat-login.2",
	} {
		if env[k] != want {
			t.Errorf("%s = %q, want %q", k, env[k], want)
		}
	}

	spec, _ = BuildJobSpec(JobInputs{Run: &models.PipelineRun{ID: 2, Number: 4}})
	if _, ok := envMap(spec.Env)["MIABI_VERSION"]; ok {
		t.Error("an unversioned run must not expose MIABI_VERSION")
	}
}

func TestBuildArgsExpandVersion(t *testing.T) {
	run := &models.PipelineRun{ID: 1, Number: 2, Version: "2.1.0", ImageTag: "v2.1.0"}
	steps := []models.PipelineStepRun{{Ordinal: 0, Name: "build", Uses: "build",
		BuildArgs: map[string]string{"VERSION": "${MIABI_VERSION}", "LABEL": "app-${MIABI_IMAGE_TAG}", "OTHER": "${HOME}"}}}
	spec, _ := BuildJobSpec(JobInputs{Run: run, Steps: steps})
	got := spec.Steps[0].Build.BuildArgs
	if got["VERSION"] != "2.1.0" || got["LABEL"] != "app-v2.1.0" || got["OTHER"] != "${HOME}" {
		t.Fatalf("build args = %v", got)
	}
	if steps[0].BuildArgs["VERSION"] != "${MIABI_VERSION}" {
		t.Fatal("the run's recorded build args must stay as written")
	}
}

func TestBuildArgsExpandCommitAndDate(t *testing.T) {
	created := time.Date(2026, 12, 24, 12, 30, 5, 999, time.FixedZone("CET", 3600))
	run := &models.PipelineRun{ID: 1, Number: 2, Commit: "abc123", CreatedAt: created}
	steps := []models.PipelineStepRun{{Ordinal: 0, Name: "build", Uses: "build", BuildArgs: map[string]string{
		"COMMIT": "${MIABI_COMMIT}", "BUILD_DATE": "${MIABI_BUILD_DATE}", "BARE": "$MIABI_COMMIT", "VERSION": "${MIABI_VERSION}",
	}}}
	spec, _ := BuildJobSpec(JobInputs{Run: run, Steps: steps})
	want := map[string]string{
		"COMMIT": "abc123", "BUILD_DATE": "2026-12-24T11:30:05Z", "BARE": "$MIABI_COMMIT",
		// No version policy, so there is no version to fill in.
		"VERSION": "${MIABI_VERSION}",
	}
	for k, v := range want {
		if got := spec.Steps[0].Build.BuildArgs[k]; got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if got := envMap(spec.Env)["MIABI_BUILD_DATE"]; got != "2026-12-24T11:30:05Z" {
		t.Errorf("steps see MIABI_BUILD_DATE = %q", got)
	}
}
