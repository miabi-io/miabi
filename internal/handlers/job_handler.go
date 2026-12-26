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

package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/logstore"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/job"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

// JobHandler exposes one-off Jobs and CronJobs scoped to an app.
type JobHandler struct {
	svc   *job.Service
	audit *audit.Logger
	logs  *logstore.Store
}

func NewJobHandler(svc *job.Service, auditLog *audit.Logger) *JobHandler {
	return &JobHandler{svc: svc, audit: auditLog}
}

func (h *JobHandler) SetLogStore(s *logstore.Store) { h.logs = s }

// LogsDownload streams a job's full captured output as a file download.
func (h *JobHandler) LogsDownload(c *okapi.Context) error {
	j, err := h.svc.Get(middlewares.WorkspaceID(c), h.jobID(c))
	if err != nil {
		return c.AbortNotFound("job not found")
	}
	return streamLogDownload(c, h.logs, j.LogRef, j.Logs, "job-"+strconv.FormatUint(uint64(j.ID), 10)+".log")
}

type RunJobRequest struct {
	Body RunJobRequestBody `json:"body"`
}

type RunJobRequestBody struct {
	ApplicationID uint     `json:"application_id" required:"true"`
	Name          string   `json:"name"`
	Command       []string `json:"command" required:"true"`
	Entrypoint    []string `json:"entrypoint"`
	Image         string   `json:"image"`
	RegistryID    *uint    `json:"registry_id"`
	// Empty inherits the app's; a restricted-profile workspace must give a non-root numeric uid.
	RunAsUser   string `json:"run_as_user"`
	TimeoutSecs int    `json:"timeout_secs"`
	// Env is the run's own variables, on top of the app's; a secret value is stored encrypted.
	Env []models.JobEnvVar `json:"env"`
	// InheritEnv false runs without the app's and stack's variables; omitted is true.
	InheritEnv *bool `json:"inherit_env"`
}

// Run creates and enqueues a one-off job in the target app's runtime context.
func (h *JobHandler) Run(c *okapi.Context, req *RunJobRequest) error {
	wsID := middlewares.WorkspaceID(c)
	actor := middlewares.UserID(c)
	env, err := h.svc.SealEnv(wsID, req.Body.Env, nil)
	if err != nil {
		return h.mapErr(c, err)
	}
	j, err := h.svc.Run(c.Request().Context(), wsID, req.Body.ApplicationID, job.RunRequest{
		Name:        req.Body.Name,
		Command:     req.Body.Command,
		Entrypoint:  req.Body.Entrypoint,
		Image:       req.Body.Image,
		RegistryID:  req.Body.RegistryID,
		RunAsUser:   req.Body.RunAsUser,
		TimeoutSecs: req.Body.TimeoutSecs,
		Env:         env,
		InheritEnv:  req.Body.InheritEnv,
		Source:      "manual",
		TriggeredBy: &actor,
	})
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "job.create", j.ID)
	return created(c, j)
}

type ListJobsRequest struct {
	AppID        uint   `query:"app_id" description:"Only jobs of this application"`
	Status       string `query:"status" enum:"pending,running,succeeded,failed,canceled,skipped"`
	Source       string `query:"source" enum:"manual,api,scheduled,gitops,apply,release,beforeRelease"`
	DeploymentID uint   `query:"deployment_id" description:"The pre-release runs that gated this deployment; the other filters are ignored"`
	Sort         string `query:"sort" enum:"name,-name,status,-status,started_at,-started_at,finished_at,-finished_at,created_at,-created_at" description:"Order by this field, - prefixed for descending; absent keeps newest first"`
}

type AppFilterRequest struct {
	AppID uint `query:"app_id" description:"Only those of this application"`
}

func (h *JobHandler) List(c *okapi.Context, req *ListJobsRequest) error {
	if req.DeploymentID > 0 {
		jobs, err := h.svc.ListForDeployment(middlewares.WorkspaceID(c), req.DeploymentID)
		if err != nil {
			return c.AbortInternalServerError("failed to list jobs", err)
		}
		return ok(c, jobs)
	}
	jobs, err := h.svc.List(middlewares.WorkspaceID(c), repositories.JobFilter{
		AppID: req.AppID, Status: models.JobStatus(req.Status), Source: req.Source,
	}, 200)
	if err != nil {
		return c.AbortInternalServerError("failed to list jobs", err)
	}
	if !sortList(c, jobs, req.Sort, jobSortFields) {
		return nil
	}
	return ok(c, jobs)
}

func (h *JobHandler) Get(c *okapi.Context) error {
	j, err := h.svc.Get(middlewares.WorkspaceID(c), h.jobID(c))
	if err != nil {
		return c.AbortNotFound("job not found")
	}
	return ok(c, j)
}

func (h *JobHandler) Cancel(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	if err := h.svc.Cancel(c.Request().Context(), wsID, h.jobID(c)); err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "job.cancel", h.jobID(c))
	return message(c, "job canceled")
}

func (h *JobHandler) Delete(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	if err := h.svc.Delete(wsID, h.jobID(c)); err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "job.delete", h.jobID(c))
	return message(c, "job deleted")
}

type CronJobRequest struct {
	Body CronJobRequestBody `json:"body"`
}

type CronJobRequestBody struct {
	ApplicationID uint     `json:"application_id"`
	Name          string   `json:"name"`
	DisplayName   string   `json:"display_name"`
	Schedule      string   `json:"schedule" required:"true"`
	Command       []string `json:"command" required:"true"`
	Entrypoint    []string `json:"entrypoint"`
	Image         string   `json:"image"`
	RegistryID    *uint    `json:"registry_id"`
	// Empty inherits the app's when each run fires.
	RunAsUser         string `json:"run_as_user"`
	TimeoutSecs       int    `json:"timeout_secs"`
	Enabled           bool   `json:"enabled"`
	ConcurrencyPolicy string `json:"concurrency_policy" enum:"allow,forbid,replace"`
	HistoryLimit      int    `json:"history_limit"`
	// Env replaces the schedule's variables; a secret sent back as the mask keeps its stored value.
	Env        []models.JobEnvVar `json:"env"`
	InheritEnv *bool              `json:"inherit_env"`
}

func (r *CronJobRequest) input() job.CronJobInput {
	return job.CronJobInput{
		Name:              r.Body.Name,
		DisplayName:       r.Body.DisplayName,
		Schedule:          r.Body.Schedule,
		Command:           r.Body.Command,
		Entrypoint:        r.Body.Entrypoint,
		Image:             r.Body.Image,
		RegistryID:        r.Body.RegistryID,
		RunAsUser:         r.Body.RunAsUser,
		TimeoutSecs:       r.Body.TimeoutSecs,
		Enabled:           r.Body.Enabled,
		ConcurrencyPolicy: r.Body.ConcurrencyPolicy,
		HistoryLimit:      r.Body.HistoryLimit,
		Env:               r.Body.Env,
		InheritEnv:        r.Body.InheritEnv,
	}
}

func (h *JobHandler) ListCronJobs(c *okapi.Context, req *AppFilterRequest) error {
	list, err := h.svc.ListCronJobs(middlewares.WorkspaceID(c), req.AppID)
	if err != nil {
		return c.AbortInternalServerError("failed to list cronjobs", err)
	}
	return ok(c, list)
}

func (h *JobHandler) CreateCronJob(c *okapi.Context, req *CronJobRequest) error {
	if req.Body.ApplicationID == 0 {
		return c.AbortBadRequest("application_id is required")
	}
	wsID := middlewares.WorkspaceID(c)
	cj, err := h.svc.CreateCronJob(wsID, req.Body.ApplicationID, req.input())
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "cronjob.create", cj.ID)
	return created(c, cj)
}

func (h *JobHandler) GetCronJob(c *okapi.Context) error {
	cj, err := h.svc.GetCronJob(middlewares.WorkspaceID(c), h.cronJobID(c))
	if err != nil {
		return c.AbortNotFound("cronjob not found")
	}
	return ok(c, cj)
}

func (h *JobHandler) UpdateCronJob(c *okapi.Context, req *CronJobRequest) error {
	wsID := middlewares.WorkspaceID(c)
	in := req.input()
	if cur, err := h.svc.GetCronJob(wsID, h.cronJobID(c)); err == nil {
		// Job placement is manifest-only, so a console edit keeps whatever pin a manifest set.
		in.PinnedServerID = cur.PinnedServerID
		if owner, owned := models.SourceOwnedElsewhere(cur.Metadata); owned && !in.OnlyToggles(cur) {
			return c.AbortWithError(http.StatusConflict, ownedErr("cronjob", owner))
		}
	}
	cj, err := h.svc.UpdateCronJob(wsID, h.cronJobID(c), in)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "cronjob.update", cj.ID)
	return ok(c, cj)
}

func (h *JobHandler) RunCronJobNow(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	actor := middlewares.UserID(c)
	j, err := h.svc.RunCronJobNow(c.Request().Context(), wsID, h.cronJobID(c), &actor)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "cronjob.run", h.cronJobID(c))
	return created(c, j)
}

func (h *JobHandler) DeleteCronJob(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	if cur, err := h.svc.GetCronJob(wsID, h.cronJobID(c)); err == nil {
		if owner, owned := models.SourceOwnedElsewhere(cur.Metadata); owned {
			return c.AbortWithError(http.StatusConflict, ownedErr("cronjob", owner))
		}
	}
	if err := h.svc.DeleteCronJob(wsID, h.cronJobID(c)); err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "cronjob.delete", h.cronJobID(c))
	return message(c, "cronjob deleted")
}

// ownedErr explains a refused console edit: the next sync or template upgrade would revert it.
func ownedErr(kind, owner string) error {
	if owner == models.ManagedByMarketplace {
		return fmt.Errorf("this %s is managed by its marketplace template; it changes with a template upgrade (run now, pause and resume stay available here)", kind)
	}
	return fmt.Errorf("this %s is managed by %s; change it in its manifest (run now, pause and resume stay available here)", kind, owner)
}

func (h *JobHandler) ListJobDefinitions(c *okapi.Context, req *AppFilterRequest) error {
	list, err := h.svc.ListDefinitions(middlewares.WorkspaceID(c), req.AppID)
	if err != nil {
		return c.AbortInternalServerError("failed to list job definitions", err)
	}
	return ok(c, list)
}

// The next sync doesn't run it again: its fingerprint is unchanged.
func (h *JobHandler) RunJobDefinition(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	actor := middlewares.UserID(c)
	id := h.definitionID(c)
	j, err := h.svc.RunDefinitionNow(c.Request().Context(), wsID, id, &actor)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "job_definition.run", id)
	return created(c, j)
}

var errTemplatePreRelease = errors.New("this application's marketplace template already runs a job before each release")

type PreReleaseRequest struct {
	Body job.PreReleaseCommand `json:"body"`
}

// GetPreRelease returns the app's console pre-release command, or null.
func (h *JobHandler) GetPreRelease(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	app, abort := h.preReleaseApp(c, wsID, false)
	if app == nil {
		return abort
	}
	def, err := h.svc.GetPreReleaseCommand(wsID, app)
	if err != nil {
		return h.mapErr(c, err)
	}
	return ok(c, def)
}

// PutPreRelease stores the command as a beforeRelease Job; the next deploy runs it.
func (h *JobHandler) PutPreRelease(c *okapi.Context, req *PreReleaseRequest) error {
	wsID := middlewares.WorkspaceID(c)
	app, abort := h.preReleaseApp(c, wsID, true)
	if app == nil {
		return abort
	}
	if app.Metadata[models.MetaManagedBy] == models.ManagedByMarketplace {
		fromTemplate, err := h.svc.HasTemplatePreRelease(app.ID)
		if err != nil {
			return h.mapErr(c, err)
		}
		if fromTemplate {
			return c.AbortWithError(http.StatusConflict, errTemplatePreRelease)
		}
	}
	def, err := h.svc.SetPreReleaseCommand(c.Request().Context(), wsID, app, req.Body)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "job_definition.pre_release.update", def.ID)
	return ok(c, def)
}

func (h *JobHandler) DeletePreRelease(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	app, abort := h.preReleaseApp(c, wsID, true)
	if app == nil {
		return abort
	}
	if err := h.svc.DeletePreReleaseCommand(c.Request().Context(), wsID, app); err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "job_definition.pre_release.delete", app.ID)
	return message(c, "pre-release command removed")
}

// preReleaseApp returns a nil app with the abort result; a GitOps app takes its Jobs from its source.
func (h *JobHandler) preReleaseApp(c *okapi.Context, wsID uint, write bool) (*models.Application, error) {
	id, err := appIDParam(c)
	if err != nil {
		return nil, c.AbortBadRequest(err.Error())
	}
	app, err := h.svc.App(wsID, id)
	if err != nil {
		return nil, h.mapErr(c, err)
	}
	if write && app.Metadata[models.MetaManagedBy] == models.ManagedByGitOps {
		return nil, c.AbortWithError(http.StatusConflict, ownedErr("application", models.ManagedByGitOps))
	}
	return app, nil
}

func (h *JobHandler) definitionID(c *okapi.Context) uint {
	id, _ := strconv.Atoi(c.Param("definitionID"))
	return uint(id)
}

func (h *JobHandler) jobID(c *okapi.Context) uint {
	id, _ := strconv.Atoi(c.Param("jobID"))
	return uint(id)
}

func (h *JobHandler) cronJobID(c *okapi.Context) uint {
	id, _ := strconv.Atoi(c.Param("cronJobID"))
	return uint(id)
}

func (h *JobHandler) mapErr(c *okapi.Context, err error) error {
	if a := quotaAbort(c, err); a != nil {
		return a
	}
	switch {
	case errors.Is(err, job.ErrNotFound):
		return c.AbortNotFound("job not found")
	case errors.Is(err, job.ErrNoCommand):
		return c.AbortBadRequest("a command is required")
	case errors.Is(err, job.ErrNoImage):
		return c.AbortBadRequest("application has no image yet; deploy it first")
	case errors.Is(err, models.ErrRunAsUserInvalid), errors.Is(err, models.ErrRunAsUserRoot):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, job.ErrInvalidSchedule):
		return c.AbortBadRequest("invalid cron schedule")
	case errors.Is(err, job.ErrInvalidEnv):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, job.ErrCronNotFound):
		return c.AbortNotFound("cronjob not found")
	case errors.Is(err, job.ErrCronNameTaken):
		return c.AbortWithError(409, err)
	case errors.Is(err, job.ErrPreReleaseInvalid):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, job.ErrPreReleaseNameTaken):
		return c.AbortWithError(409, err)
	case errors.Is(err, job.ErrDefinitionNotFound):
		return c.AbortNotFound("job definition not found")
	case errors.Is(err, job.ErrNotTerminal):
		return c.AbortWithError(409, err)
	case errors.Is(err, job.ErrVolumesSplit):
		return c.AbortWithError(409, err)
	case errors.Is(err, job.ErrNodeVolumeConflict):
		return c.AbortWithError(409, err)
	case errors.Is(err, job.ErrAlreadyDone):
		return c.AbortWithError(409, err)
	default:
		return c.AbortInternalServerError("job operation failed", err)
	}
}

func (h *JobHandler) record(c *okapi.Context, wsID uint, action string, id uint) {
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{ActorID: &actor, WorkspaceID: &wsID, Action: action, TargetType: "job", TargetID: strconv.Itoa(int(id)), IP: c.RealIP()})
}
