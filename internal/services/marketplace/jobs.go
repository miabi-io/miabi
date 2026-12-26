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
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/crypto"
	"github.com/miabi-io/miabi/internal/services/job"
	"github.com/miabi-io/miabi/internal/services/marketplace/manifest"
)

// ErrUpgradeJob stops an upgrade before any app changes, since the new version would start without its migration.
var ErrUpgradeJob = errors.New("a job the new version needs before it starts could not be saved")

type JobStore interface {
	CheckCronJobQuota(workspaceID uint, adding int) error
	CreateCronJob(workspaceID, appID uint, in job.CronJobInput) (*models.CronJob, error)
	UpdateCronJob(workspaceID, id uint, in job.CronJobInput) (*models.CronJob, error)
	GetCronJob(workspaceID, id uint) (*models.CronJob, error)
	GetCronJobByName(workspaceID uint, name string) (*models.CronJob, error)
	DeleteCronJob(workspaceID, id uint) error
	SaveDefinition(ctx context.Context, workspaceID uint, in job.DefinitionInput, run bool) (*models.JobDefinition, *models.Job, error)
	GetDefinition(workspaceID, id uint) (*models.JobDefinition, error)
	GetDefinitionByName(workspaceID uint, name string) (*models.JobDefinition, error)
	DeleteDefinition(ctx context.Context, workspaceID, id uint) error
}

func (s *Service) SetJobs(j JobStore) { s.jobStore = j }

type InstalledJob struct {
	ID   uint   `json:"id"`
	Kind string `json:"kind"` // cronjob | job
	Name string `json:"name"`
}

type JobChange struct {
	Name      string `json:"name"`
	App       string `json:"app"`
	Kind      string `json:"kind"` // added | removed | changed
	Schedule  string `json:"schedule,omitempty"`
	RunPolicy string `json:"run_policy,omitempty"`
}

func (s *Service) checkJobs(workspaceID uint, m *manifest.Manifest) error {
	if len(m.Jobs) == 0 {
		return nil
	}
	if s.jobStore == nil {
		return fmt.Errorf("%w: this server cannot run template jobs", ErrInvalidTemplate)
	}
	crons := 0
	for i := range m.Jobs {
		if m.Jobs[i].Scheduled() {
			crons++
		}
	}
	if crons == 0 {
		return nil
	}
	if err := s.jobStore.CheckCronJobQuota(workspaceID, crons); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	return nil
}

func (s *Service) createJobs(ctx context.Context, workspaceID uint, m *manifest.Manifest, created []*models.Application, r *manifest.Renderer, label string, pins map[string]string) (map[string]models.TemplateJobRef, []InstalledJob, error) {
	apps := map[string]uint{}
	for i, a := range m.Applications {
		apps[a.Name] = created[i].ID
	}
	refs := map[string]models.TemplateJobRef{}
	var out []InstalledJob
	for _, j := range m.Jobs {
		env, err := jobEnv(r, j, nil, nil)
		if err != nil {
			return nil, nil, fmt.Errorf("job %q: %w", j.Name, err)
		}
		saved, err := s.saveJob(ctx, workspaceID, m, j, apps[j.App], nil, env, label, pins[j.Name])
		if err != nil {
			return nil, nil, fmt.Errorf("create job %q: %w", j.Name, err)
		}
		refs[j.Name] = models.TemplateJobRef{Kind: saved.Kind, ID: saved.ID}
		out = append(out, *saved)
	}
	return refs, out, nil
}

type liveJob struct {
	ref      models.TemplateJobRef
	name     string
	appID    uint
	env      models.JobEnv
	metadata models.Metadata
	cron     *models.CronJob
}

func (s *Service) findJob(workspaceID uint, ref models.TemplateJobRef) *liveJob {
	if ref.Kind == models.TemplateJobCron {
		if cj, err := s.jobStore.GetCronJob(workspaceID, ref.ID); err == nil {
			return &liveJob{ref: ref, name: cj.Name, appID: cj.ApplicationID, env: cj.Env, metadata: cj.Metadata, cron: cj}
		}
		return nil
	}
	if d, err := s.jobStore.GetDefinition(workspaceID, ref.ID); err == nil {
		return &liveJob{ref: ref, name: d.Name, appID: d.ApplicationID, env: d.Env, metadata: d.Metadata}
	}
	return nil
}

func (s *Service) deleteJob(ctx context.Context, workspaceID uint, ref models.TemplateJobRef) error {
	if ref.Kind == models.TemplateJobCron {
		return s.jobStore.DeleteCronJob(workspaceID, ref.ID)
	}
	return s.jobStore.DeleteDefinition(ctx, workspaceID, ref.ID)
}

func jobKind(j manifest.JobSpec) string {
	if j.Scheduled() {
		return models.TemplateJobCron
	}
	return models.TemplateJobDefinition
}

// saveJob updates cur, or creates the job under a free name when cur is nil.
func (s *Service) saveJob(ctx context.Context, workspaceID uint, m *manifest.Manifest, j manifest.JobSpec, appID uint, cur *liveJob, env models.JobEnv, label, pin string) (*InstalledJob, error) {
	name := ""
	if cur != nil {
		name = cur.name
	} else {
		var err error
		// SaveDefinition upserts by name, so a taken name would overwrite someone else's job.
		if name, err = resourceName(label, j.Name, func(candidate string) (bool, error) {
			_, cronErr := s.jobStore.GetCronJobByName(workspaceID, candidate)
			_, defErr := s.jobStore.GetDefinitionByName(workspaceID, candidate)
			return cronErr == nil || defErr == nil, nil
		}); err != nil {
			return nil, err
		}
	}
	meta := models.SetBuiltin(models.Metadata{},
		models.MetaManagedBy, models.ManagedByMarketplace,
		models.MetaTemplate, m.Metadata.Name,
		models.MetaTemplateVersion, m.Metadata.Version)
	image := jobImage(j, pin)

	if !j.Scheduled() {
		def, _, err := s.jobStore.SaveDefinition(ctx, workspaceID, job.DefinitionInput{
			Name: name, ApplicationID: appID, Command: j.Command, Entrypoint: j.Entrypoint, Image: image,
			TimeoutSecs: j.TimeoutSeconds, Env: env, InheritEnv: j.InheritEnv, RunPolicy: j.RunPolicy,
			HistoryLimit: j.HistoryLimit, BackoffLimit: j.BackoffLimit, Metadata: meta,
		}, false)
		if err != nil {
			return nil, err
		}
		return &InstalledJob{ID: def.ID, Kind: models.TemplateJobDefinition, Name: def.Name}, nil
	}

	in := job.CronJobInput{
		Schedule: j.Schedule, Command: j.Command, Entrypoint: j.Entrypoint, Image: image,
		Env: env, InheritEnv: j.InheritEnv, TimeoutSecs: j.TimeoutSeconds, Enabled: true,
		ConcurrencyPolicy: j.ConcurrencyPolicy, HistoryLimit: j.HistoryLimit, Metadata: meta,
	}
	var cj *models.CronJob
	var err error
	if cur != nil {
		in.Enabled, in.PinnedServerID = cur.cron.Enabled, cur.cron.PinnedServerID
		cj, err = s.jobStore.UpdateCronJob(workspaceID, cur.ref.ID, in)
	} else {
		in.Name = name
		cj, err = s.jobStore.CreateCronJob(workspaceID, appID, in)
	}
	if err != nil {
		return nil, err
	}
	return &InstalledJob{ID: cj.ID, Kind: models.TemplateJobCron, Name: cj.Name}, nil
}

// jobImage is empty when the job runs its application's own image.
func jobImage(j manifest.JobSpec, pin string) string {
	switch {
	case j.Image == "":
		return ""
	case pin != "":
		return j.Image + "@" + pin
	}
	return models.ComposeImageRef(j.Image, j.Tag)
}

// jobEnv keeps a stored value whose template text is unchanged: an upgrade can't render database credentials or passwords again.
func jobEnv(r *manifest.Renderer, j manifest.JobSpec, old *manifest.JobSpec, stored models.JobEnv) (models.JobEnv, error) {
	secret := secretSet(j.SecretEnv)
	out := make(models.JobEnv, 0, len(j.Env))
	for _, k := range slices.Sorted(maps.Keys(j.Env)) {
		cur, has := stored.Lookup(k)
		if has && old != nil && old.Env[k] == j.Env[k] {
			if cur.IsSecret {
				cur.Value = models.JobEnvMask
			}
			cur.IsSecret = cur.IsSecret || secret[k]
			out = append(out, cur)
			continue
		}
		v, err := renderEnvValue(r, j.Name, k, j.Env[k])
		if err != nil {
			return nil, fmt.Errorf("env %s can't be resolved: %w", k, err)
		}
		out = append(out, models.JobEnvVar{Key: k, Value: v, IsSecret: secret[k]})
	}
	return out, nil
}

func unmaskJobEnv(env, stored models.JobEnv) (models.JobEnv, error) {
	out := slices.Clone(env)
	for i, v := range out {
		if !v.IsSecret || v.Value != models.JobEnvMask {
			continue
		}
		cur, _ := stored.Lookup(v.Key)
		plain, err := crypto.Decrypt(cur.Value)
		if err != nil {
			return nil, fmt.Errorf("read env %s: %w", v.Key, err)
		}
		out[i].Value = plain
	}
	return out, nil
}

func jobsByName(m *manifest.Manifest) map[string]manifest.JobSpec {
	out := map[string]manifest.JobSpec{}
	if m != nil {
		for _, j := range m.Jobs {
			out[j.Name] = j
		}
	}
	return out
}

func diffJobs(oldM, newM *manifest.Manifest) []JobChange {
	oldJobs, newJobs := jobsByName(oldM), jobsByName(newM)
	out := []JobChange{}
	change := func(j manifest.JobSpec, kind string) {
		out = append(out, JobChange{Name: j.Name, App: j.App, Kind: kind, Schedule: j.Schedule, RunPolicy: j.RunPolicy})
	}
	for _, name := range slices.Sorted(maps.Keys(newJobs)) {
		oj, existed := oldJobs[name]
		switch {
		case !existed:
			change(newJobs[name], "added")
		case !reflect.DeepEqual(oj, newJobs[name]):
			change(newJobs[name], "changed")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(oldJobs)) {
		if _, ok := newJobs[name]; !ok {
			change(oldJobs[name], "removed")
		}
	}
	return out
}

// jobWarnings covers what an upgrade's jobs can't do on their own: a missing app, or a second pre-release command.
func (s *Service) jobWarnings(workspaceID uint, oldM, newM *manifest.Manifest, byName map[string]uint) []string {
	if len(newM.Jobs) == 0 {
		return nil
	}
	if s.jobStore == nil {
		return []string{"this version ships jobs, but this server cannot run them"}
	}
	var out []string
	oldJobs := jobsByName(oldM)
	for _, j := range newM.Jobs {
		var app *models.Application
		if id, ok := byName[j.App]; ok {
			app, _ = s.getApp(workspaceID, id)
		}
		if app == nil {
			out = append(out, fmt.Sprintf("job %q runs in app %q, which is not installed — skipped", j.Name, j.App))
			continue
		}
		if _, existed := oldJobs[j.Name]; existed || j.RunPolicy != manifest.RunBeforeRelease {
			continue
		}
		if def, err := s.jobStore.GetDefinitionByName(workspaceID, job.PreReleaseName(app.Name)); err == nil && def.Metadata[models.MetaManagedBy] == models.ManagedByUser {
			out = append(out, fmt.Sprintf("app %q has its own pre-release command and this version adds job %q — both run before each release; remove yours if they do the same work", j.App, j.Name))
		}
	}
	return out
}

// upgradeJobs runs before any app changes; it only fails when a beforeRelease job can't be saved.
func (s *Service) upgradeJobs(ctx context.Context, workspaceID uint, rec *models.TemplateInstall, oldM, newM *manifest.Manifest, byName map[string]uint, r *manifest.Renderer, pins map[string]string, res *UpgradeApplyResult) error {
	if len(newM.Jobs) == 0 && len(rec.JobRefs) == 0 {
		return nil
	}
	res.Warnings = append(res.Warnings, s.jobWarnings(workspaceID, oldM, newM, byName)...)
	if s.jobStore == nil {
		return nil
	}
	oldJobs, newJobs := jobsByName(oldM), jobsByName(newM)
	refs := maps.Clone(rec.JobRefs)
	if refs == nil {
		refs = map[string]models.TemplateJobRef{}
	}
	defer func() { rec.JobRefs = refs }()

	// The fatal ones go first, so a refused upgrade leaves the other jobs as they were.
	ordered := slices.Clone(newM.Jobs)
	slices.SortStableFunc(ordered, func(a, b manifest.JobSpec) int {
		return boolOrder(a.RunPolicy == manifest.RunBeforeRelease) - boolOrder(b.RunPolicy == manifest.RunBeforeRelease)
	})
	for _, j := range ordered {
		err := s.upgradeJob(ctx, workspaceID, rec, newM, j, oldJobs, byName, refs, r, pins[j.Name], res)
		if err == nil {
			continue
		}
		if j.RunPolicy == manifest.RunBeforeRelease {
			return fmt.Errorf("%w: job %q: %w", ErrUpgradeJob, j.Name, err)
		}
		res.Warnings = append(res.Warnings, fmt.Sprintf("job %q was not updated: %v", j.Name, err))
	}

	for _, name := range slices.Sorted(maps.Keys(refs)) {
		if _, kept := newJobs[name]; kept {
			continue
		}
		if cur := s.findJob(workspaceID, refs[name]); cur != nil {
			if !templateOwned(cur) {
				res.Warnings = append(res.Warnings, fmt.Sprintf("job %q was removed from the template, but the marketplace no longer manages it — left in place", cur.name))
				delete(refs, name)
				continue
			}
			if err := s.deleteJob(ctx, workspaceID, cur.ref); err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("remove job %q: %v", cur.name, err))
				continue
			}
			res.JobsRemoved = append(res.JobsRemoved, cur.name)
		}
		delete(refs, name)
	}
	return nil
}

func (s *Service) upgradeJob(ctx context.Context, workspaceID uint, rec *models.TemplateInstall, m *manifest.Manifest, j manifest.JobSpec, oldJobs map[string]manifest.JobSpec, byName map[string]uint, refs map[string]models.TemplateJobRef, r *manifest.Renderer, pin string, res *UpgradeApplyResult) error {
	appID, ok := byName[j.App]
	if !ok {
		return nil
	}
	if _, err := s.getApp(workspaceID, appID); err != nil {
		return nil
	}
	var cur *liveJob
	if ref, known := refs[j.Name]; known {
		cur = s.findJob(workspaceID, ref)
	}
	if cur != nil && !templateOwned(cur) {
		res.Warnings = append(res.Warnings, fmt.Sprintf("job %q is no longer managed by the marketplace — left as it is", cur.name))
		return nil
	}
	var old *manifest.JobSpec
	var stored models.JobEnv
	if oj, existed := oldJobs[j.Name]; existed && cur != nil {
		old, stored = &oj, cur.env
	}
	env, err := jobEnv(r, j, old, stored)
	if err != nil {
		return err
	}
	// An app or kind can't be changed in place, and a masked secret only resolves against the job that stores it.
	var replaced *liveJob
	if cur != nil && (cur.appID != appID || cur.ref.Kind != jobKind(j)) {
		if env, err = unmaskJobEnv(env, cur.env); err != nil {
			return err
		}
		replaced, cur = cur, nil
	}
	saved, err := s.saveJob(ctx, workspaceID, m, j, appID, cur, env, installLabel(rec, m), pin)
	if err != nil {
		return err
	}
	refs[j.Name] = models.TemplateJobRef{Kind: saved.Kind, ID: saved.ID}
	if replaced != nil {
		if err := s.deleteJob(ctx, workspaceID, replaced.ref); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("job %q was replaced by %q but could not be removed: %v", replaced.name, saved.Name, err))
		}
	}
	switch {
	case replaced != nil:
		res.JobsUpdated = append(res.JobsUpdated, saved.Name)
	case cur == nil:
		res.JobsCreated = append(res.JobsCreated, saved.Name)
	case old == nil || !reflect.DeepEqual(*old, j):
		res.JobsUpdated = append(res.JobsUpdated, saved.Name)
	}
	return nil
}

func templateOwned(j *liveJob) bool {
	return j.metadata[models.MetaManagedBy] == models.ManagedByMarketplace
}

func boolOrder(first bool) int {
	if first {
		return 0
	}
	return 1
}

func appRefs(m *manifest.Manifest, apps []*models.Application) map[string]uint {
	out := map[string]uint{}
	for i, a := range m.Applications {
		if i < len(apps) {
			out[a.Name] = apps[i].ID
		}
	}
	return out
}
