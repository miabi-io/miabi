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

package marketplace

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/crypto"
	"github.com/miabi-io/miabi/internal/services/job"
	"github.com/miabi-io/miabi/internal/services/marketplace/manifest"
)

var errMissing = errors.New("not found")

type fakeJobs struct {
	next     uint
	crons    map[uint]*models.CronJob
	defs     map[uint]*models.JobDefinition
	saveErr  error
	quotaErr error
	adding   int
}

func newFakeJobs() *fakeJobs {
	return &fakeJobs{crons: map[uint]*models.CronJob{}, defs: map[uint]*models.JobDefinition{}}
}

// seal mirrors job.Service.SealEnv: a masked secret keeps what is stored.
func seal(in, cur models.JobEnv) models.JobEnv {
	out := slices.Clone(in)
	for i, v := range out {
		if v.IsSecret && v.Value == models.JobEnvMask {
			out[i], _ = cur.Lookup(v.Key)
		} else if v.IsSecret {
			out[i].Value, _ = crypto.EncryptWS(1, v.Value)
		}
	}
	return out
}

func (f *fakeJobs) CheckCronJobQuota(_ uint, adding int) error {
	f.adding = adding
	return f.quotaErr
}

func (f *fakeJobs) CreateCronJob(ws, app uint, in job.CronJobInput) (*models.CronJob, error) {
	f.next++
	f.crons[f.next] = &models.CronJob{ID: f.next, WorkspaceID: ws, ApplicationID: app, Name: in.Name, Schedule: in.Schedule,
		Image: in.Image, Env: seal(in.Env, nil), Enabled: in.Enabled, Metadata: in.Metadata}
	return f.crons[f.next], nil
}

func (f *fakeJobs) UpdateCronJob(_, id uint, in job.CronJobInput) (*models.CronJob, error) {
	cj := f.crons[id]
	cj.Schedule, cj.Env, cj.Enabled, cj.Metadata = in.Schedule, seal(in.Env, cj.Env), in.Enabled, in.Metadata
	return cj, nil
}

func (f *fakeJobs) GetCronJob(_, id uint) (*models.CronJob, error) {
	if cj := f.crons[id]; cj != nil {
		return cj, nil
	}
	return nil, errMissing
}

func (f *fakeJobs) GetCronJobByName(_ uint, name string) (*models.CronJob, error) {
	for _, cj := range f.crons {
		if cj.Name == name {
			return cj, nil
		}
	}
	return nil, errMissing
}

func (f *fakeJobs) DeleteCronJob(_, id uint) error {
	delete(f.crons, id)
	return nil
}

func (f *fakeJobs) SaveDefinition(_ context.Context, ws uint, in job.DefinitionInput, run bool) (*models.JobDefinition, *models.Job, error) {
	if f.saveErr != nil {
		return nil, nil, f.saveErr
	}
	if run {
		return nil, nil, errors.New("a template job must not run on save")
	}
	d, err := f.GetDefinitionByName(ws, in.Name)
	if err != nil {
		f.next++
		d = &models.JobDefinition{ID: f.next, WorkspaceID: ws, ApplicationID: in.ApplicationID, Name: in.Name}
		f.defs[d.ID] = d
	}
	d.Command, d.Image, d.RunPolicy, d.Metadata, d.Env = in.Command, in.Image, in.RunPolicy, in.Metadata, seal(in.Env, d.Env)
	return d, nil, nil
}

func (f *fakeJobs) GetDefinition(_, id uint) (*models.JobDefinition, error) {
	if d := f.defs[id]; d != nil {
		return d, nil
	}
	return nil, errMissing
}

func (f *fakeJobs) GetDefinitionByName(_ uint, name string) (*models.JobDefinition, error) {
	for _, d := range f.defs {
		if d.Name == name {
			return d, nil
		}
	}
	return nil, errMissing
}

func (f *fakeJobs) DeleteDefinition(_ context.Context, _, id uint) error {
	delete(f.defs, id)
	return nil
}

func jobService(f *fakeJobs, apps ...models.Application) *Service {
	return &Service{jobStore: f, getApp: func(_, id uint) (*models.Application, error) {
		for i := range apps {
			if apps[i].ID == id {
				return &apps[i], nil
			}
		}
		return nil, errMissing
	}}
}

func jobManifest(version string, jobs ...manifest.JobSpec) *manifest.Manifest {
	return &manifest.Manifest{
		Metadata:     manifest.Metadata{Name: "demo", DisplayName: "Demo", Version: version},
		Applications: []manifest.AppSpec{{Name: "web", Primary: true, Image: "web"}, {Name: "worker", Image: "worker"}},
		Jobs:         jobs,
	}
}

func migrateJob() manifest.JobSpec {
	return manifest.JobSpec{Name: "migrate", App: "web", RunPolicy: manifest.RunBeforeRelease, TimeoutSeconds: 60,
		Command: []string{"migrate"}, Env: map[string]string{"TOKEN": "{{ .inputs.token }}"}, SecretEnv: []string{"TOKEN"}}
}

func cleanupJob() manifest.JobSpec {
	return manifest.JobSpec{Name: "cleanup", App: "web", Schedule: "0 3 * * *", Command: []string{"cleanup"}}
}

type jobInstall struct {
	svc  *Service
	jobs *fakeJobs
	rec  *models.TemplateInstall
	m    *manifest.Manifest
}

func installJobs(t *testing.T, jobs ...manifest.JobSpec) *jobInstall {
	t.Helper()
	f := newFakeJobs()
	web, worker := models.Application{ID: 10, Name: "demo-web"}, models.Application{ID: 11, Name: "demo-worker"}
	s := jobService(f, web, worker)
	m := jobManifest("1.0.0", jobs...)
	r := manifest.NewRenderer(manifest.Context{Inputs: map[string]string{"token": "s3cret"}})
	refs, _, err := s.createJobs(context.Background(), 1, m, []*models.Application{&web, &worker}, r, "Demo", nil)
	if err != nil {
		t.Fatal(err)
	}
	return &jobInstall{svc: s, jobs: f, m: m, rec: &models.TemplateInstall{DisplayName: "Demo", JobRefs: refs}}
}

// upgrade renders without the token, as a real upgrade does: a password input is never stored.
func (i *jobInstall) upgrade(jobs ...manifest.JobSpec) (*UpgradeApplyResult, error) {
	res := &UpgradeApplyResult{}
	next := jobManifest("1.1.0", jobs...)
	err := i.svc.upgradeJobs(context.Background(), 1, i.rec, i.m, next, map[string]uint{"web": 10, "worker": 11}, manifest.NewRenderer(manifest.Context{}), nil, res)
	return res, err
}

func TestCreateJobsNamesAroundExisting(t *testing.T) {
	i := installJobs(t, migrateJob(), cleanupJob())
	r := manifest.NewRenderer(manifest.Context{Inputs: map[string]string{"token": "x"}})
	apps := []*models.Application{{ID: 20}, {ID: 21}}
	_, jobs, err := i.svc.createJobs(context.Background(), 1, i.m, apps, r, "Demo", nil)
	if err != nil {
		t.Fatal(err)
	}
	if jobs[0].Name != "demo-migrate-1" || jobs[1].Name != "demo-cleanup-1" {
		t.Errorf("second install's jobs = %+v", jobs)
	}
	first := i.jobs.defs[i.rec.JobRefs["migrate"].ID]
	if first.ApplicationID != 10 || first.Metadata[models.MetaManagedBy] != models.ManagedByMarketplace {
		t.Errorf("first install's job changed: %+v", first)
	}
}

func TestUpgradeKeepsStoredEnvAndPause(t *testing.T) {
	i := installJobs(t, migrateJob(), cleanupJob())
	cron := i.jobs.crons[i.rec.JobRefs["cleanup"].ID]
	cron.Enabled = false

	migrate, cleanup := migrateJob(), cleanupJob()
	migrate.Command = []string{"migrate", "--all"}
	cleanup.Schedule = "0 4 * * *"
	res, err := i.upgrade(migrate, cleanup)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.JobsUpdated) != 2 || len(res.Warnings) != 0 {
		t.Errorf("result = %+v", res)
	}
	if cron.Enabled || cron.Schedule != "0 4 * * *" {
		t.Errorf("cron = %+v; want the new schedule, still paused", cron)
	}
	def := i.jobs.defs[i.rec.JobRefs["migrate"].ID]
	v, _ := def.Env.Lookup("TOKEN")
	if got, _ := crypto.Decrypt(v.Value); got != "s3cret" || len(def.Command) != 2 {
		t.Errorf("definition = %+v, token = %q", def, got)
	}
}

func TestUpgradeMovesAndSwitchesJobs(t *testing.T) {
	i := installJobs(t, migrateJob(), cleanupJob())
	migrate, cleanup := migrateJob(), cleanupJob()
	migrate.App = "worker"
	cleanup.Schedule, cleanup.RunPolicy = "", manifest.RunOnRelease
	res, err := i.upgrade(migrate, cleanup)
	if err != nil {
		t.Fatal(err)
	}
	if len(i.jobs.crons) != 0 || len(i.jobs.defs) != 2 || len(res.JobsUpdated) != 2 {
		t.Fatalf("crons = %v, defs = %v, result = %+v", i.jobs.crons, i.jobs.defs, res)
	}
	def := i.jobs.defs[i.rec.JobRefs["migrate"].ID]
	v, _ := def.Env.Lookup("TOKEN")
	if got, _ := crypto.Decrypt(v.Value); def.ApplicationID != 11 || got != "s3cret" {
		t.Errorf("moved job = %+v, token = %q", def, got)
	}
}

func TestUpgradeRemovesOnlyTemplateJobs(t *testing.T) {
	i := installJobs(t, migrateJob(), cleanupJob())
	i.jobs.crons[i.rec.JobRefs["cleanup"].ID].Metadata = models.Metadata{models.MetaManagedBy: models.ManagedByApply}
	res, err := i.upgrade()
	if err != nil {
		t.Fatal(err)
	}
	if len(i.jobs.defs) != 0 || len(i.jobs.crons) != 1 || len(i.rec.JobRefs) != 0 {
		t.Errorf("defs = %v, crons = %v, refs = %v", i.jobs.defs, i.jobs.crons, i.rec.JobRefs)
	}
	if len(res.JobsRemoved) != 1 || len(res.Warnings) != 1 {
		t.Errorf("result = %+v", res)
	}
}

func TestUpgradeStopsWhenAMigrationCannotBeSaved(t *testing.T) {
	i := installJobs(t, cleanupJob())
	cleanup := cleanupJob()
	cleanup.Schedule = "0 4 * * *"

	if _, err := i.upgrade(cleanup, migrateJob()); !errors.Is(err, ErrUpgradeJob) {
		t.Fatalf("unresolvable env: err = %v", err)
	}
	migrate := migrateJob()
	migrate.Env, migrate.SecretEnv = nil, nil
	i.jobs.saveErr = errors.New("db down")
	if _, err := i.upgrade(cleanup, migrate); !errors.Is(err, ErrUpgradeJob) {
		t.Fatalf("failed save: err = %v", err)
	}
	if got := i.jobs.crons[i.rec.JobRefs["cleanup"].ID].Schedule; got != "0 3 * * *" {
		t.Errorf("schedule = %q; a refused upgrade must not touch other jobs", got)
	}

	i.jobs.saveErr = nil
	if _, err := i.upgrade(cleanup, migrate); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if len(i.jobs.defs) != 1 || i.jobs.crons[i.rec.JobRefs["cleanup"].ID].Schedule != "0 4 * * *" {
		t.Error("the retry should apply both jobs")
	}
}

func TestJobWarnings(t *testing.T) {
	i := installJobs(t)
	_, _, _ = i.jobs.SaveDefinition(context.Background(), 1, job.DefinitionInput{Name: job.PreReleaseName("demo-web"),
		ApplicationID: 10, Metadata: models.Metadata{models.MetaManagedBy: models.ManagedByUser}}, false)
	orphan := cleanupJob()
	orphan.App = "worker"
	got := i.svc.jobWarnings(1, i.m, jobManifest("1.1.0", migrateJob(), orphan), map[string]uint{"web": 10})
	if len(got) != 2 || !strings.Contains(got[0], "pre-release command") || !strings.Contains(got[1], "not installed") {
		t.Errorf("warnings = %v", got)
	}
}

func TestCheckJobs(t *testing.T) {
	f := newFakeJobs()
	s := jobService(f)
	if err := s.checkJobs(1, jobManifest("1.0.0", migrateJob())); err != nil || f.adding != 0 {
		t.Errorf("a run-policy job needs no cronjob quota: err = %v, adding = %d", err, f.adding)
	}
	f.quotaErr = errors.New("over quota")
	if err := s.checkJobs(1, jobManifest("1.0.0", migrateJob(), cleanupJob())); !errors.Is(err, f.quotaErr) || !isUserError(err) || f.adding != 1 {
		t.Errorf("err = %v, adding = %d", err, f.adding)
	}
	if err := (&Service{}).checkJobs(1, jobManifest("1.0.0", migrateJob())); err == nil {
		t.Error("jobs without a job service must be refused")
	}
}

func TestDiffJobs(t *testing.T) {
	changed := cleanupJob()
	changed.Schedule = "@daily"
	old := jobManifest("1.0.0", cleanupJob(), manifest.JobSpec{Name: "gone", App: "web"})
	kinds := map[string]string{}
	for _, c := range diffJobs(old, jobManifest("1.1.0", changed, migrateJob())) {
		kinds[c.Name] = c.Kind
	}
	if len(kinds) != 3 || kinds["cleanup"] != "changed" || kinds["migrate"] != "added" || kinds["gone"] != "removed" {
		t.Errorf("kinds = %v", kinds)
	}
	if got := diffJobs(old, old); len(got) != 0 {
		t.Errorf("no change = %v", got)
	}
}

func TestJobImage(t *testing.T) {
	j := manifest.JobSpec{Image: "ghcr.io/a/migrate", Tag: "2"}
	if got := jobImage(j, ""); got != "ghcr.io/a/migrate:2" {
		t.Errorf("by tag = %q", got)
	}
	if got := jobImage(j, "sha256:ab"); got != "ghcr.io/a/migrate@sha256:ab" {
		t.Errorf("pinned = %q", got)
	}
	if got := jobImage(manifest.JobSpec{}, "sha256:ab"); got != "" {
		t.Errorf("the app's image = %q", got)
	}
}

func TestInstalledAppsAfterTheAppListChanged(t *testing.T) {
	s := jobService(nil,
		models.Application{ID: 1, DisplayName: "Status migrate"},
		models.Application{ID: 2, DisplayName: "Status web"},
		models.Application{ID: 3, DisplayName: "Status worker"})
	m := jobManifest("1.0.0")
	rec := &models.TemplateInstall{DisplayName: "Status", AppIDs: []uint{1, 2, 3}}
	if got := s.installedApps(1, rec, m); got["web"] != 2 || got["worker"] != 3 {
		t.Errorf("legacy install after a dropped app = %v", got)
	}
	rec.AppIDs = []uint{2, 3}
	if got := s.installedApps(1, rec, m); got["web"] != 2 || got["worker"] != 3 {
		t.Errorf("legacy install by position = %v", got)
	}
	rec.AppRefs = map[string]uint{"web": 3}
	if got := s.installedApps(1, rec, m); len(got) != 1 || got["web"] != 3 {
		t.Errorf("recorded refs must win: %v", got)
	}
}
