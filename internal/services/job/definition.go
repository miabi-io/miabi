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

package job

import (
	"context"
	"errors"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/gorm"
)

var (
	ErrDefinitionNotFound = errors.New("job definition not found")
	ErrDefinitionAppMoved = errors.New("a job definition cannot move to another application; delete it and create it again")
)

// DefinitionInput is a declared Job as the apply engine hands it over.
type DefinitionInput struct {
	Name          string
	ApplicationID uint
	Command       []string
	Entrypoint    []string
	Image         string
	RegistryID    *uint
	RunAsUser     string
	TimeoutSecs   int
	// Env is plaintext here; the service seals it.
	Env           models.JobEnv
	InheritEnv    *bool
	RunPolicy     string
	WaitForDeploy bool
	HistoryLimit  int
	BackoffLimit  int
	// SpecHash is the manifest's fingerprint of the run template.
	SpecHash string
	// PinnedServerID pins every run to a node; nil keeps the current pin, 0 clears it.
	PinnedServerID *uint
	Metadata       models.Metadata
	Annotations    models.Metadata
}

// SaveDefinition runs a new onRelease definition against an active release so the first sync isn't a no-op.
func (s *Service) SaveDefinition(ctx context.Context, workspaceID uint, in DefinitionInput, run bool) (*models.JobDefinition, *models.Job, error) {
	if len(in.Command) == 0 {
		return nil, nil, ErrNoCommand
	}
	app, err := s.apps.FindInWorkspace(workspaceID, in.ApplicationID)
	if err != nil {
		return nil, nil, ErrNotFound
	}
	runAsUser, err := s.checkRunAsUser(app, in.RunAsUser)
	if err != nil {
		return nil, nil, err
	}
	def, err := s.repo.FindJobDefinitionByName(workspaceID, in.Name)
	created := false
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		def = &models.JobDefinition{WorkspaceID: workspaceID, ApplicationID: in.ApplicationID, Name: in.Name}
		created = true
	case err != nil:
		return nil, nil, err
	case def.ApplicationID != in.ApplicationID:
		return nil, nil, ErrDefinitionAppMoved
	}
	def.Command = in.Command
	def.Entrypoint = in.Entrypoint
	def.Image = in.Image
	def.RegistryID = in.RegistryID
	def.RunAsUser = runAsUser
	if def.Env, err = s.SealEnv(workspaceID, in.Env, def.Env); err != nil {
		return nil, nil, err
	}
	def.InheritEnv = inheritOrDefault(in.InheritEnv)
	def.TimeoutSecs = in.TimeoutSecs
	def.RunPolicy = runPolicy(in.RunPolicy)
	def.WaitForDeploy = in.WaitForDeploy
	def.HistoryLimit = in.HistoryLimit
	def.BackoffLimit = in.BackoffLimit
	def.SpecHash = in.SpecHash
	if in.PinnedServerID != nil {
		if err := s.checkPin(app, *in.PinnedServerID); err != nil {
			return nil, nil, err
		}
		def.PinnedServerID = *in.PinnedServerID
	}
	def.Metadata = in.Metadata
	def.Annotations = in.Annotations
	if created {
		err = s.repo.CreateJobDefinition(def)
	} else {
		err = s.repo.UpdateJobDefinition(def)
	}
	if err != nil {
		return nil, nil, err
	}
	if def.RunPolicy == models.JobRunBeforeRelease {
		return def, nil, nil
	}
	if def.RunPolicy == models.JobRunOnRelease {
		if created && run {
			j, err := s.runOnActiveRelease(ctx, def)
			return def, j, err
		}
		return def, nil, nil
	}
	if !run {
		return def, nil, nil
	}
	source := models.JobSourceGitOps
	if def.Metadata[models.MetaManagedBy] == models.ManagedByApply {
		source = models.JobSourceApply
	}
	j, err := s.runDefinition(ctx, def, source, nil)
	return def, j, err
}

// RunFailed retries only the definition's latest run, so superseded runs are left as they ended.
func (s *Service) RunFailed(jobID uint) {
	j, err := s.repo.FindByID(jobID)
	if err != nil || j.JobDefinitionID == nil || j.Status != models.JobFailed {
		return
	}
	def, err := s.repo.FindJobDefinitionInWorkspace(j.WorkspaceID, *j.JobDefinitionID)
	if err != nil || def.LastJobID == nil || *def.LastJobID != j.ID {
		return
	}
	attempt := max(j.Attempt, 1)
	if attempt > def.BackoffLimit {
		return
	}
	if _, err := s.runAttempt(context.Background(), def, j.Source, j.TriggeredByID, attempt+1); err != nil {
		logger.Error("retry job", "definition", def.Name, "attempt", attempt+1, "error", err)
	}
}

// A deploy in flight runs it on activation instead.
func (s *Service) runOnActiveRelease(ctx context.Context, def *models.JobDefinition) (*models.Job, error) {
	if s.deployments != nil {
		if _, err := s.deployments.InProgressByApp(def.ApplicationID); err == nil {
			return nil, nil
		}
	}
	rel, err := s.releases.FindActive(def.ApplicationID)
	if err != nil {
		return nil, nil
	}
	won, err := s.repo.ClaimRelease(def.ID, rel.ID)
	if err != nil || !won {
		return nil, err
	}
	return s.runDefinition(ctx, def, models.JobSourceRelease, nil)
}

// ReleaseActivated runs each definition once per release, even when several processes report the activation.
func (s *Service) ReleaseActivated(appID, releaseID uint) {
	defs, err := s.repo.ListOnReleaseDefinitions(appID)
	if err != nil {
		logger.Error("list onRelease job definitions", "app", appID, "error", err)
		return
	}
	for i := range defs {
		def := &defs[i]
		won, err := s.repo.ClaimRelease(def.ID, releaseID)
		if err != nil || !won {
			continue
		}
		if _, err := s.runDefinition(context.Background(), def, models.JobSourceRelease, nil); err != nil {
			logger.Error("run onRelease job", "definition", def.Name, "app", appID, "release", releaseID, "error", err)
		}
	}
}

// A waitForDeploy definition run during a deploy is held until that deploy ends.
func (s *Service) runDefinition(ctx context.Context, def *models.JobDefinition, source string, triggeredBy *uint) (*models.Job, error) {
	return s.runAttempt(ctx, def, source, triggeredBy, 1)
}

func (s *Service) runAttempt(ctx context.Context, def *models.JobDefinition, source string, triggeredBy *uint, attempt int) (*models.Job, error) {
	req := RunRequest{
		Attempt:         attempt,
		Name:            def.Name,
		Command:         def.Command,
		Entrypoint:      def.Entrypoint,
		Image:           def.Image,
		RegistryID:      def.RegistryID,
		RunAsUser:       def.RunAsUser,
		Env:             def.Env,
		InheritEnv:      def.InheritEnv,
		ServerID:        def.PinnedServerID,
		TimeoutSecs:     def.TimeoutSecs,
		Source:          source,
		TriggeredBy:     triggeredBy,
		JobDefinitionID: &def.ID,
	}
	if def.WaitForDeploy && def.RunPolicy == models.JobRunOnChange && s.deployments != nil {
		if d, err := s.deployments.InProgressByApp(def.ApplicationID); err == nil {
			req.WaitDeploymentID = &d.ID
		}
	}
	j, err := s.Run(ctx, def.WorkspaceID, def.ApplicationID, req)
	if err != nil {
		return nil, err
	}
	def.LastJobID = &j.ID
	_ = s.repo.SetDefinitionLastJob(def.ID, j.ID)
	keep := def.HistoryLimit
	if keep <= 0 {
		keep = defaultHistoryLimit
	}
	_ = s.repo.PruneDefinitionHistory(def.ID, keep)
	return j, nil
}

// BeforeReleaseDefinitions returns an app's beforeRelease definitions in name order, the order a deploy runs them.
func (s *Service) BeforeReleaseDefinitions(appID uint) ([]models.JobDefinition, error) {
	return s.repo.ListBeforeReleaseDefinitions(appID)
}

// SucceededForDeployment reports whether a retried deploy already ran this definition to success.
func (s *Service) SucceededForDeployment(defID, deploymentID uint) bool {
	ok, err := s.repo.SucceededForDeployment(defID, deploymentID)
	return err == nil && ok
}

// NewBeforeReleaseRun stores a pending run in the deploy's image; the deploy worker runs it inline, never the queue.
func (s *Service) NewBeforeReleaseRun(def *models.JobDefinition, deploymentID uint, image string, attempt int) (*models.Job, error) {
	s.endInterruptedRuns(def.ID, deploymentID)
	j, err := s.newRun(def.WorkspaceID, def.ApplicationID, RunRequest{
		Attempt: attempt, Name: def.Name, Command: def.Command, Entrypoint: def.Entrypoint,
		Image: def.Image, RegistryID: def.RegistryID, RunAsUser: def.RunAsUser,
		Env: def.Env, InheritEnv: def.InheritEnv, ServerID: def.PinnedServerID,
		TimeoutSecs: def.TimeoutSecs, Source: models.JobSourceBeforeRelease,
		JobDefinitionID: &def.ID, ReleaseImage: image, DeploymentID: &deploymentID,
	})
	if err != nil {
		return nil, err
	}
	_ = s.repo.SetDefinitionLastJob(def.ID, j.ID)
	keep := def.HistoryLimit
	if keep <= 0 {
		keep = defaultHistoryLimit
	}
	_ = s.repo.PruneDefinitionHistory(def.ID, keep)
	return j, nil
}

// The deploy lock lets only one worker run a deployment, so an unfinished run of it was cut off by a worker restart.
func (s *Service) endInterruptedRuns(defID, deploymentID uint) {
	stale, err := s.repo.ActiveForDeployment(defID, deploymentID)
	if err != nil {
		return
	}
	now := time.Now()
	for i := range stale {
		j := &stale[i]
		j.Error = "interrupted: the worker restarted and the deploy ran it again"
		j.FinishedAt = &now
		_ = s.cancelJob(context.Background(), j)
	}
}

// RunDefinitionNow leaves the fingerprint unchanged so the next sync doesn't run it again.
func (s *Service) RunDefinitionNow(ctx context.Context, workspaceID, id uint, triggeredBy *uint) (*models.Job, error) {
	def, err := s.repo.FindJobDefinitionInWorkspace(workspaceID, id)
	if err != nil {
		return nil, ErrDefinitionNotFound
	}
	return s.runDefinition(ctx, def, models.JobSourceManual, triggeredBy)
}

func (s *Service) GetDefinition(workspaceID, id uint) (*models.JobDefinition, error) {
	def, err := s.repo.FindJobDefinitionInWorkspace(workspaceID, id)
	if err != nil {
		return nil, ErrDefinitionNotFound
	}
	return def, nil
}

// GetDefinitionByName loads a definition by its workspace-unique name.
func (s *Service) GetDefinitionByName(workspaceID uint, name string) (*models.JobDefinition, error) {
	def, err := s.repo.FindJobDefinitionByName(workspaceID, name)
	if err != nil {
		return nil, ErrDefinitionNotFound
	}
	return def, nil
}

func (s *Service) ListDefinitions(workspaceID, appID uint) ([]models.JobDefinition, error) {
	list, err := s.repo.ListJobDefinitions(workspaceID, appID)
	if err != nil {
		return nil, err
	}
	var last []uint
	for i := range list {
		if list[i].LastJobID != nil {
			last = append(last, *list[i].LastJobID)
		}
	}
	status, _ := s.repo.StatusOf(last)
	names := s.appNames(workspaceID)
	for i := range list {
		list[i].AppName = names[list[i].ApplicationID]
		if list[i].PinnedServerID != 0 {
			list[i].Node = s.pinName(list[i].PinnedServerID)
		}
		if list[i].LastJobID != nil {
			list[i].LastStatus = status[*list[i].LastJobID]
		}
	}
	return list, nil
}

func (s *Service) LastRunStatus(def *models.JobDefinition) models.JobStatus {
	if def.LastJobID == nil {
		return ""
	}
	status, _ := s.repo.StatusOf([]uint{*def.LastJobID})
	return status[*def.LastJobID]
}

// DeleteDefinition cancels active runs but keeps finished ones as history.
func (s *Service) DeleteDefinition(ctx context.Context, workspaceID, id uint) error {
	def, err := s.repo.FindJobDefinitionInWorkspace(workspaceID, id)
	if err != nil {
		return ErrDefinitionNotFound
	}
	active, _ := s.repo.ActiveByDefinition(def.ID)
	for i := range active {
		_ = s.cancelJob(ctx, &active[i])
	}
	return s.repo.DeleteJobDefinition(def.ID)
}

func runPolicy(p string) string {
	switch p {
	case models.JobRunOnce, models.JobRunOnRelease, models.JobRunBeforeRelease:
		return p
	default:
		return models.JobRunOnChange
	}
}
