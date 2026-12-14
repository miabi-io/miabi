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
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/enterprise"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/backup"
	"github.com/miabi-io/miabi/internal/services/restores"
)

type RunBackupSetRequest struct {
	Body RunBackupSetRequestBody `json:"body"`
}

type RunBackupSetRequestBody struct {
	Comment     string `json:"comment"`
	Concurrency int    `json:"concurrency"`
}

// The capability rides along because a developer may not be able to read the backup settings.
type BackupSetsResponse struct {
	Sets         []models.DatabaseBackupSet `json:"sets"`
	S3Configured bool                       `json:"s3_configured"`
	Entitled     bool                       `json:"entitled"`
}

type BackupDeleteResult struct {
	Deleted bool `json:"deleted"`
}

// ListSets returns an instance's recovery points, newest first.
func (h *BackupHandler) ListSets(c *okapi.Context) error {
	inst, err := h.loadInstance(c)
	if err != nil {
		return c.AbortNotFound("database instance not found")
	}
	sets, err := h.svc.ListSets(inst.ID)
	if err != nil {
		return c.AbortInternalServerError("failed to list backup sets", err)
	}
	return ok(c, BackupSetsResponse{
		Sets:         sets,
		S3Configured: h.s3Configured(inst.WorkspaceID),
		Entitled:     h.ee.Has(enterprise.FlagRecoveryPoints),
	})
}

// s3Configured reports whether the workspace has a usable object-storage target.
func (h *BackupHandler) s3Configured(workspaceID uint) bool {
	if h.settings == nil {
		return false
	}
	cfg, _, err := h.settings.DatabaseBackupTarget(workspaceID)
	return err == nil && cfg != nil
}

func (h *BackupHandler) RunSet(c *okapi.Context, req *RunBackupSetRequest) error {
	if err := h.ee.Require(enterprise.FlagRecoveryPoints); err != nil {
		return entitlementAbort(c, err)
	}
	inst, err := h.loadInstance(c)
	if err != nil {
		return c.AbortNotFound("database instance not found")
	}
	dest, err := h.setDestination(inst.WorkspaceID)
	if err != nil {
		return c.AbortInternalServerError("failed to resolve the backup destination", err)
	}
	if busy, a := restoreBusy(c, h.restores, models.Restore{InstanceID: inst.ID}, "take the recovery point once it finishes"); busy {
		return a
	}
	set, err := h.svc.RunSetInBackground(inst, backup.SetOptions{
		Trigger:     "manual",
		Comment:     req.Body.Comment,
		Concurrency: req.Body.Concurrency,
		RequestedBy: userIDPtr(c),
	}, dest)
	switch {
	case errors.Is(err, backup.ErrSetAlreadyRunning):
		return c.AbortWithError(http.StatusConflict, err)
	case errors.Is(err, backup.ErrS3Required):
		return c.AbortBadRequest("recovery points need the workspace S3 backup target — configure it under Workspace settings → Backups")
	case errors.Is(err, backup.ErrNoDatabases):
		return c.AbortBadRequest("this instance has no database to back up")
	case errors.Is(err, backup.ErrUnsupportedEngine):
		return c.AbortBadRequest("this engine does not support database backups")
	case err != nil:
		return c.AbortInternalServerError("failed to run the backup set", err)
	}
	h.record(c, inst.WorkspaceID, "database.backup_set_run", set.ID)
	return accepted(c, set)
}

// DeleteSet removes a recovery point and every artifact it carries.
func (h *BackupHandler) DeleteSet(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	set, err := h.loadSet(c, wsID)
	if err != nil {
		return c.AbortNotFound("backup set not found")
	}
	if err := h.svc.DeleteSet(c.Request().Context(), set); err != nil {
		return c.AbortInternalServerError("failed to delete the backup set", err)
	}
	h.record(c, wsID, "database.backup_set_delete", set.ID)
	return ok(c, BackupDeleteResult{Deleted: true})
}

// Same target as per-database backups, so a set is encrypted on exactly the same terms.
func (h *BackupHandler) setDestination(workspaceID uint) (backup.Destination, error) {
	if h.settings == nil {
		return backup.Destination{Type: "local"}, nil
	}
	return h.settings.DatabaseDestination(workspaceID)
}

func (h *BackupHandler) loadInstance(c *okapi.Context) (*models.DatabaseInstance, error) {
	id, err := strconv.Atoi(c.Param("databaseID"))
	if err != nil || id <= 0 {
		return nil, errors.New("invalid instance id")
	}
	return h.dbs.FindInWorkspace(middlewares.WorkspaceID(c), uint(id))
}

func (h *BackupHandler) loadSet(c *okapi.Context, workspaceID uint) (*models.DatabaseBackupSet, error) {
	id, err := strconv.Atoi(c.Param("setID"))
	if err != nil || id <= 0 {
		return nil, errors.New("invalid set id")
	}
	return h.sets.FindInWorkspace(workspaceID, uint(id))
}

// Read-only: it reads the cleartext descriptors and writes nothing.
func (h *BackupHandler) DiscoverSets(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	if h.settings == nil {
		return c.AbortBadRequest("workspace backup settings are not available")
	}
	cfg, base, err := h.settings.DatabaseBackupTarget(wsID)
	if err != nil {
		return c.AbortInternalServerError("failed to read the backup target", err)
	}
	if cfg == nil {
		return c.AbortBadRequest("recovery points need the workspace S3 backup target — configure it under Workspace settings → Backups")
	}
	// Optional: without it the list still shows what exists, just not what opens.
	pass, _ := h.settings.DatabaseBackupPassphrase(wsID)

	found, err := h.svc.DiscoverSets(c.Request().Context(), cfg, base, pass)
	if err != nil {
		return c.AbortInternalServerError("failed to read the bucket", err)
	}
	return ok(c, found)
}

// AdoptSetRequest names the recovery point to pull into this workspace's history.
type AdoptSetRequest struct {
	Body AdoptSetRequestBody `json:"body"`
}

type AdoptSetRequestBody struct {
	Ref string `json:"ref" required:"true"`
}

// Creates rows only and touches no data.
func (h *BackupHandler) AdoptSet(c *okapi.Context, req *AdoptSetRequest) error {
	if err := h.ee.Require(enterprise.FlagRecoveryPoints); err != nil {
		return entitlementAbort(c, err)
	}
	inst, err := h.loadInstance(c)
	if err != nil {
		return c.AbortNotFound("database instance not found")
	}
	cfg, base, err := h.bucketFor(inst.WorkspaceID)
	if err != nil {
		return c.AbortBadRequest(err.Error())
	}
	res, err := h.svc.AdoptSet(c.Request().Context(), cfg, base, inst, strings.TrimSpace(req.Body.Ref))
	switch {
	case errors.Is(err, backup.ErrSetNotInBucket):
		return c.AbortNotFound("no recovery point with that ref is in the bucket")
	case errors.Is(err, backup.ErrEngineMismatch):
		return c.AbortBadRequest(err.Error())
	case err != nil:
		return c.AbortInternalServerError("failed to adopt the recovery point", err)
	}
	h.record(c, inst.WorkspaceID, "database.backup_set_adopt", res.SetID)
	return ok(c, res)
}

// RestoreSetRequest carries the restore method for a whole recovery point.
type RestoreSetRequest struct {
	Body RestoreSetRequestBody `json:"body"`
}

type RestoreSetRequestBody struct {
	Method string `json:"method" enum:"normal,force"`
	// AllowVersionMismatch loads dumps taken from a newer engine anyway.
	AllowVersionMismatch bool `json:"allow_version_mismatch"`
	// AgeIdentity reads age-encrypted artifacts when the workspace stores no identity.
	AgeIdentity string `json:"age_identity"`
}

// RestoreSet restores every database in a recovery point.
func (h *BackupHandler) RestoreSet(c *okapi.Context, req *RestoreSetRequest) error {
	wsID := middlewares.WorkspaceID(c)
	set, err := h.loadSet(c, wsID)
	if err != nil {
		return c.AbortNotFound("backup set not found")
	}
	inst, err := h.dbs.FindInWorkspace(wsID, set.InstanceID)
	if err != nil {
		return c.AbortNotFound("database instance not found")
	}
	dest, err := h.setDestination(wsID)
	if err != nil {
		return c.AbortInternalServerError("failed to resolve the backup destination", err)
	}
	if req.Body.AgeIdentity != "" {
		dest.AgeIdentity = req.Body.AgeIdentity
	}
	force := req.Body.Method == "force"
	switch err := h.svc.PrecheckSet(inst, set, req.Body.AllowVersionMismatch); {
	case errors.Is(err, backup.ErrNoBackupFile):
		return c.AbortBadRequest("this recovery point has no artifacts to restore")
	case errors.Is(err, backup.ErrRestoreVersionTooNew):
		return c.AbortBadRequest(err.Error() + " — restore into a matching or newer engine, or confirm to override")
	case err != nil:
		return c.AbortInternalServerError("failed to restore the recovery point", err)
	}
	if h.svc.SetRunning(inst.ID) {
		return c.AbortWithError(http.StatusConflict, errors.New("a recovery point of this instance is running; restore once it finishes"))
	}
	rec, err := h.restores.Start(&models.Restore{
		WorkspaceID: wsID, Kind: models.RestoreRecoveryPoint, InstanceID: inst.ID,
		Source: set.Ref, SourceID: set.ID, Force: force, RequestedByID: userIDPtr(c),
	}, inst.Name, fmt.Sprintf("/databases/%d", inst.ID), func(ctx context.Context) (restores.Outcome, error) {
		res, err := h.svc.RestoreSet(ctx, inst, set, dest, force, req.Body.AllowVersionMismatch)
		if err != nil {
			return restores.Outcome{}, err
		}
		return restores.Outcome{Restored: res.Restored, Failed: res.Failed}, nil
	})
	if errors.Is(err, restores.ErrRunning) {
		return c.AbortWithError(http.StatusConflict, err)
	}
	if err != nil {
		return c.AbortInternalServerError("failed to restore the recovery point", err)
	}
	h.record(c, wsID, "database.backup_set_restore", set.ID)
	return accepted(c, rec)
}

// bucketFor resolves the workspace's object-storage target, or says why it cannot.
func (h *BackupHandler) bucketFor(workspaceID uint) (*backup.S3Config, string, error) {
	if h.settings == nil {
		return nil, "", errors.New("workspace backup settings are not available")
	}
	cfg, base, err := h.settings.DatabaseBackupTarget(workspaceID)
	if err != nil {
		return nil, "", err
	}
	if cfg == nil {
		return nil, "", errors.New("recovery points need the workspace S3 backup target — configure it under Workspace settings → Backups")
	}
	return cfg, base, nil
}

// VerifySet re-checks a recovery point against the bucket on demand.
func (h *BackupHandler) VerifySet(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	set, err := h.loadSet(c, wsID)
	if err != nil {
		return c.AbortNotFound("backup set not found")
	}
	cfg, _, err := h.bucketFor(wsID)
	if err != nil {
		return c.AbortBadRequest(err.Error())
	}
	pass, _ := h.settings.DatabaseBackupPassphrase(wsID)
	res, err := h.svc.VerifySet(c.Request().Context(), cfg, set, pass)
	if err != nil {
		return c.AbortInternalServerError("failed to verify the recovery point", err)
	}
	h.record(c, wsID, "database.backup_set_verify", set.ID)
	return ok(c, res)
}

// The kit never carries the data key, so it is only useful with the passphrase too.
func (h *BackupHandler) RecoveryKit(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	set, err := h.loadSet(c, wsID)
	if err != nil {
		return c.AbortNotFound("backup set not found")
	}
	filename, body, err := h.svc.RecoveryKit(set)
	if err != nil {
		return c.AbortInternalServerError("failed to build the recovery kit", err)
	}
	h.record(c, wsID, "database.backup_set_recovery_kit", set.ID)
	c.SetHeader("Content-Type", "text/markdown; charset=utf-8")
	c.SetHeader("Content-Disposition", `attachment; filename="`+filename+`"`)
	c.SetHeader("Content-Length", strconv.Itoa(len(body)))
	w := c.Response()
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	return nil
}

// SetScheduleRequest creates or replaces an instance's recovery-point schedule.
type SetScheduleRequest struct {
	Body SetScheduleRequestBody `json:"body"`
}

type SetScheduleRequestBody struct {
	Cron          string `json:"cron" required:"true"`
	MaxSets       int    `json:"max_sets"`
	RetentionDays int    `json:"retention_days"`
	Concurrency   int    `json:"concurrency"`
	Enabled       bool   `json:"enabled"`
}

// ListSetSchedules returns an instance's recovery-point schedules.
func (h *BackupHandler) ListSetSchedules(c *okapi.Context) error {
	inst, err := h.loadInstance(c)
	if err != nil {
		return c.AbortNotFound("database instance not found")
	}
	out, err := h.sets.ListSchedulesByInstance(inst.ID)
	if err != nil {
		return c.AbortInternalServerError("failed to list schedules", err)
	}
	return ok(c, out)
}

// CreateSetSchedule schedules recovery points for the instance.
func (h *BackupHandler) CreateSetSchedule(c *okapi.Context, req *SetScheduleRequest) error {
	if err := h.ee.RequireMutable(enterprise.FlagRecoveryPoints); err != nil {
		return entitlementAbort(c, err)
	}
	inst, err := h.loadInstance(c)
	if err != nil {
		return c.AbortNotFound("database instance not found")
	}
	// Refuse a schedule that could only ever fail.
	if !h.s3Configured(inst.WorkspaceID) {
		return c.AbortBadRequest("recovery points need the workspace S3 backup target — configure it under Workspace settings → Backups")
	}
	sched := &models.DatabaseBackupSetSchedule{
		WorkspaceID:   inst.WorkspaceID,
		InstanceID:    inst.ID,
		Cron:          strings.TrimSpace(req.Body.Cron),
		Enabled:       req.Body.Enabled,
		MaxSets:       req.Body.MaxSets,
		RetentionDays: req.Body.RetentionDays,
		Concurrency:   req.Body.Concurrency,
	}
	if err := h.sets.CreateSchedule(sched); err != nil {
		return c.AbortInternalServerError("failed to create the schedule", err)
	}
	if h.cron != nil && sched.Enabled {
		h.cron.RegisterSet(*sched)
	}
	h.record(c, inst.WorkspaceID, "database.backup_set_schedule_create", sched.ID)
	return ok(c, sched)
}

// DeleteSetSchedule removes a recovery-point schedule.
func (h *BackupHandler) DeleteSetSchedule(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	id, err := strconv.Atoi(c.Param("scheduleID"))
	if err != nil || id <= 0 {
		return c.AbortBadRequest("invalid schedule id")
	}
	sched, err := h.sets.FindScheduleInWorkspace(wsID, uint(id))
	if err != nil {
		return c.AbortNotFound("schedule not found")
	}
	if sched.ManagedBy != "" {
		return c.AbortConflict("this schedule is declared in a manifest; remove the recoveryPoints block there instead")
	}
	if err := h.sets.DeleteSchedule(sched.ID); err != nil {
		return c.AbortInternalServerError("failed to delete the schedule", err)
	}
	if h.cron != nil {
		h.cron.UnregisterSet(sched.ID)
	}
	h.record(c, wsID, "database.backup_set_schedule_delete", sched.ID)
	return ok(c, BackupDeleteResult{Deleted: true})
}

// Restores lists the instance's recent restores, so the console can show one still running.
func (h *BackupHandler) Restores(c *okapi.Context) error {
	inst, err := h.loadInstance(c)
	if err != nil {
		return c.AbortNotFound("database instance not found")
	}
	list, err := h.restores.ForInstance(inst.WorkspaceID, inst.ID)
	if err != nil {
		return c.AbortInternalServerError("failed to list restores", err)
	}
	return ok(c, list)
}
