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
	"io"
	"net/http"
	"strconv"

	"strings"

	cronpkg "github.com/miabi-io/miabi/internal/cron"
	"github.com/miabi-io/miabi/internal/enterprise"
	"github.com/miabi-io/miabi/internal/logstore"
	"github.com/miabi-io/miabi/internal/middlewares"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/backup"
	"github.com/miabi-io/miabi/internal/services/backupsettings"
	"github.com/miabi-io/miabi/internal/services/restores"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

type BackupHandler struct {
	svc             *backup.Service
	ee              enterprise.EE
	dbs             *repositories.DatabaseRepository
	repo            *repositories.BackupRepository
	sets            *repositories.DatabaseBackupSetRepository
	settings        *backupsettings.Service
	cron            *cronpkg.Manager
	audit           *audit.Logger
	maxRestoreBytes int64
	logs            *logstore.Store
	restores        *restores.Runner
}

// SetRestores wires the background restore runner; restores and backups refuse to overlap through it.
func (h *BackupHandler) SetRestores(r *restores.Runner) { h.restores = r }

// restoreBusy is false once a refusal is written, since okapi's abort helpers return nil.
func restoreBusy(c *okapi.Context, r *restores.Runner, target models.Restore, what string) (bool, error) {
	live, err := r.Live(target)
	if err != nil {
		return true, c.AbortInternalServerError("check running restores", err)
	}
	if live != nil {
		return true, c.AbortWithError(http.StatusConflict, fmt.Errorf("a restore from %s is running; %s", live.Source, what))
	}
	return false, nil
}

func NewBackupHandler(svc *backup.Service, dbs *repositories.DatabaseRepository, repo *repositories.BackupRepository, sets *repositories.DatabaseBackupSetRepository, settings *backupsettings.Service, cron *cronpkg.Manager, ee enterprise.EE, auditLog *audit.Logger, maxRestoreMB int) *BackupHandler {
	return &BackupHandler{svc: svc, ee: ee, dbs: dbs, repo: repo, sets: sets, settings: settings, cron: cron, audit: auditLog, maxRestoreBytes: int64(maxRestoreMB) * 1024 * 1024}
}

func (h *BackupHandler) SetLogStore(s *logstore.Store) { h.logs = s }

// LogsDownload streams a backup run's full log as a file download.
func (h *BackupHandler) LogsDownload(c *okapi.Context) error {
	db, err := h.loadDB(c)
	if err != nil {
		return c.AbortNotFound("database not found")
	}
	b, err := h.loadBackup(c, db.WorkspaceID)
	if err != nil {
		return c.AbortNotFound("backup not found")
	}
	return streamLogDownload(c, h.logs, b.LogRef, b.Logs, "backup-"+strconv.FormatUint(uint64(b.ID), 10)+".log")
}

// S3Body is the S3 destination configuration shared by backup requests.
type S3Body struct {
	Endpoint       string `json:"endpoint"`
	Bucket         string `json:"bucket"`
	Region         string `json:"region"`
	AccessKey      string `json:"access_key"`
	SecretKey      string `json:"secret_key"`
	Path           string `json:"path"`
	UseSSL         bool   `json:"use_ssl"`
	ForcePathStyle bool   `json:"force_path_style"`
}

func (b *S3Body) toConfig() *backup.S3Config {
	if b == nil {
		return nil
	}
	return &backup.S3Config{
		Endpoint: b.Endpoint, Bucket: b.Bucket, Region: b.Region,
		AccessKey: b.AccessKey, SecretKey: b.SecretKey, Path: b.Path,
		UseSSL: b.UseSSL, ForcePathStyle: b.ForcePathStyle,
	}
}

type RunBackupRequest struct {
	Body RunBackupRequestBody `json:"body"`
}

type RunBackupRequestBody struct {
	Destination string  `json:"destination" enum:"local,s3"`
	S3          *S3Body `json:"s3"`
	Comment     string  `json:"comment" maxLength:"200"`
}

type UpdateBackupRequest struct {
	Body UpdateBackupRequestBody `json:"body"`
}

type UpdateBackupRequestBody struct {
	Comment *string `json:"comment" maxLength:"200"`
	Pinned  *bool   `json:"pinned"`
}

type RestoreRequest struct {
	Body RestoreRequestBody `json:"body"`
}

type RestoreRequestBody struct {
	S3 *S3Body `json:"s3"`
	// "force" drops and recreates the database first.
	Method string `json:"method" enum:"normal,force"`
	// Refused by default: the failure lands mid-restore, over a database a force run may have dropped.
	AllowVersionMismatch bool `json:"allow_version_mismatch"`
	// Used for this restore only, never stored.
	AgeIdentity string `json:"age_identity"`
}

type CreateScheduleRequest struct {
	Body CreateScheduleRequestBody `json:"body"`
}

type CreateScheduleRequestBody struct {
	Cron          string `json:"cron" required:"true"`
	MaxBackups    int    `json:"max_backups" min:"0" max:"1000"`
	RetentionDays int    `json:"retention_days" min:"0" max:"3650"`
}

func (h *BackupHandler) List(c *okapi.Context) error {
	db, err := h.loadDB(c)
	if err != nil {
		return c.AbortNotFound("database not found")
	}
	backups, err := h.svc.List(db.ID)
	if err != nil {
		return c.AbortInternalServerError("failed to list backups", err)
	}
	return ok(c, backups)
}

// Run triggers a manual backup (synchronous).
func (h *BackupHandler) Run(c *okapi.Context, req *RunBackupRequest) error {
	db, err := h.loadDB(c)
	if err != nil {
		return c.AbortNotFound("database not found")
	}
	inst, err := h.instanceFor(db)
	if err != nil {
		return c.AbortNotFound("database instance not found")
	}
	dest := backup.Destination{Type: req.Body.Destination, S3: req.Body.S3.toConfig()}
	if h.settings != nil {
		if wd, derr := h.settings.DatabaseDestination(db.WorkspaceID); derr == nil {
			if dest.S3 == nil && wd.S3 != nil {
				dest = wd
			}
			dest.GPGPassphrase, dest.AgeRecipients, dest.AgeIdentity, dest.SkipVerify =
				wd.GPGPassphrase, wd.AgeRecipients, wd.AgeIdentity, wd.SkipVerify
		}
	}
	if busy, a := restoreBusy(c, h.restores, models.Restore{InstanceID: inst.ID, DatabaseID: db.ID}, "back it up once it finishes"); busy {
		return a
	}
	b, err := h.svc.RunInBackground(inst, db,
		backup.RunOptions{Trigger: "manual", Comment: strings.TrimSpace(req.Body.Comment), RequestedBy: userIDPtr(c)}, dest)
	if err != nil {
		if errors.Is(err, backup.ErrUnsupportedEngine) {
			return c.AbortBadRequest("backups are not supported for this engine yet")
		}
		if errors.Is(err, backup.ErrAlreadyRunning) {
			return c.AbortWithError(http.StatusConflict, err)
		}
		return c.AbortInternalServerError("failed to run backup", err)
	}
	h.record(c, db.WorkspaceID, "backup.run", b.ID)
	return accepted(c, b)
}

// Update edits a backup's comment and retention pin.
func (h *BackupHandler) Update(c *okapi.Context, req *UpdateBackupRequest) error {
	db, err := h.loadDB(c)
	if err != nil {
		return c.AbortNotFound("database not found")
	}
	b, err := h.loadBackup(c, db.WorkspaceID)
	if err != nil {
		return c.AbortNotFound("backup not found")
	}
	if err := h.svc.Annotate(b, req.Body.Comment, req.Body.Pinned); err != nil {
		return c.AbortInternalServerError("failed to update backup", err)
	}
	h.record(c, db.WorkspaceID, "backup.update", b.ID)
	return ok(c, b)
}

// Restore restores a database from a backup.
func (h *BackupHandler) Restore(c *okapi.Context, req *RestoreRequest) error {
	db, err := h.loadDB(c)
	if err != nil {
		return c.AbortNotFound("database not found")
	}
	inst, err := h.instanceFor(db)
	if err != nil {
		return c.AbortNotFound("database instance not found")
	}
	b, err := h.loadBackup(c, db.WorkspaceID)
	if err != nil {
		return c.AbortNotFound("backup not found")
	}
	dest := backup.Destination{Type: b.Destination, S3: req.Body.S3.toConfig()}
	if h.settings != nil {
		if pass, perr := h.settings.DatabaseBackupPassphrase(db.WorkspaceID); perr == nil {
			dest.GPGPassphrase = pass
		}
		if _, id, aerr := h.settings.BackupAge(db.WorkspaceID); aerr == nil {
			dest.AgeIdentity = id
		}
	}
	if req.Body.AgeIdentity != "" {
		dest.AgeIdentity = req.Body.AgeIdentity
	}
	if b.Destination == "s3" && dest.S3 == nil && h.settings != nil {
		if cfg, _, terr := h.settings.DatabaseBackupTarget(db.WorkspaceID); terr == nil && cfg != nil {
			dest.S3 = cfg
		}
	}
	force := req.Body.Method == "force"
	spec, err := h.svc.RestoreSpecFor(inst, b, dest, force, req.Body.AllowVersionMismatch)
	switch {
	case errors.Is(err, backup.ErrRestoreVersionTooNew):
		return c.AbortBadRequest(err.Error() + " — restore into a matching or newer engine, or confirm to override")
	case errors.Is(err, backup.ErrAgeIdentityRequired):
		return c.AbortBadRequest(err.Error() + " — store one in the workspace backup settings, or provide it with this restore")
	case errors.Is(err, backup.ErrNoBackupFile), errors.Is(err, backup.ErrUnsupportedEngine):
		return c.AbortBadRequest(err.Error())
	case err != nil:
		return c.AbortInternalServerError("restore failed", err)
	}
	if h.svc.BackupRunning(db.ID) {
		return c.AbortWithError(http.StatusConflict, errors.New("a backup of this database is running; restore once it finishes"))
	}
	rec, err := h.restores.Start(&models.Restore{
		WorkspaceID: db.WorkspaceID, Kind: models.RestoreDatabase, InstanceID: inst.ID, DatabaseID: db.ID,
		Source: fmt.Sprintf("backup #%d", b.Number), SourceID: b.ID, Force: force, RequestedByID: userIDPtr(c),
	}, db.Name, fmt.Sprintf("/databases/%d", inst.ID), func(ctx context.Context) (restores.Outcome, error) {
		return restores.Outcome{}, h.svc.Restore(ctx, inst, db, spec)
	})
	if errors.Is(err, restores.ErrRunning) {
		return c.AbortWithError(http.StatusConflict, err)
	}
	if err != nil {
		return c.AbortInternalServerError("restore failed", err)
	}
	h.record(c, db.WorkspaceID, "backup.restore", b.ID)
	return accepted(c, rec)
}

func allowedDump(name string) bool {
	name = strings.ToLower(name)
	return strings.HasSuffix(name, ".sql.gz") || strings.HasSuffix(name, ".sql") || strings.HasSuffix(name, ".dump")
}

func (h *BackupHandler) RestoreFile(c *okapi.Context) error {
	db, err := h.loadDB(c)
	if err != nil {
		return c.AbortNotFound("database not found")
	}
	inst, err := h.instanceFor(db)
	if err != nil {
		return c.AbortNotFound("database instance not found")
	}
	file, header, err := c.Request().FormFile("file")
	if err != nil {
		return c.AbortBadRequest("a dump file is required (field 'file')")
	}
	defer func() { _ = file.Close() }()
	if !allowedDump(header.Filename) {
		return c.AbortBadRequest("unsupported file type (use .sql.gz, .sql, or .dump)")
	}
	if h.maxRestoreBytes > 0 && header.Size > h.maxRestoreBytes {
		return c.AbortBadRequest("file exceeds the maximum restore size")
	}
	force := c.Request().FormValue("method") == "force"
	// Refused before the upload is staged, so a busy database doesn't cost a copy that is thrown away.
	if h.svc.BackupRunning(db.ID) {
		return c.AbortWithError(http.StatusConflict, errors.New("a backup of this database is running; restore once it finishes"))
	}
	target := models.Restore{InstanceID: inst.ID, DatabaseID: db.ID}
	if busy, a := restoreBusy(c, h.restores, target, "restore once it finishes"); busy {
		return a
	}
	spec, cleanup, err := h.svc.StageUpload(c.Request().Context(), inst, db, header.Filename, file, header.Size, force)
	if errors.Is(err, backup.ErrUnsupportedEngine) {
		return c.AbortBadRequest("backups are not supported for this engine yet")
	}
	if err != nil {
		return c.AbortInternalServerError("upload the dump", err)
	}
	rec, err := h.restores.Start(&models.Restore{
		WorkspaceID: db.WorkspaceID, Kind: models.RestoreDatabase, InstanceID: inst.ID, DatabaseID: db.ID,
		Source: "uploaded file " + header.Filename, Force: force, RequestedByID: userIDPtr(c),
	}, db.Name, fmt.Sprintf("/databases/%d", inst.ID), func(ctx context.Context) (restores.Outcome, error) {
		defer cleanup()
		return restores.Outcome{}, h.svc.Restore(ctx, inst, db, spec)
	})
	if err != nil {
		cleanup()
		if errors.Is(err, restores.ErrRunning) {
			return c.AbortWithError(http.StatusConflict, err)
		}
		return c.AbortInternalServerError("restore failed", err)
	}
	h.record(c, db.WorkspaceID, "backup.restore_upload", db.ID)
	return accepted(c, rec)
}

// Delete removes a backup and (for local backups) its artifact file.
func (h *BackupHandler) Delete(c *okapi.Context) error {
	db, err := h.loadDB(c)
	if err != nil {
		return c.AbortNotFound("database not found")
	}
	b, err := h.loadBackup(c, db.WorkspaceID)
	if err != nil {
		return c.AbortNotFound("backup not found")
	}
	if err := h.svc.Delete(c.Request().Context(), b); err != nil {
		return c.AbortInternalServerError("failed to delete backup", err)
	}
	h.record(c, db.WorkspaceID, "backup.delete", b.ID)
	return message(c, "backup deleted")
}

// Download streams a local backup artifact to the client.
func (h *BackupHandler) Download(c *okapi.Context) error {
	db, err := h.loadDB(c)
	if err != nil {
		return c.AbortNotFound("database not found")
	}
	b, err := h.loadBackup(c, db.WorkspaceID)
	if err != nil {
		return c.AbortNotFound("backup not found")
	}
	rc, size, filename, err := h.svc.Download(c.Request().Context(), b)
	if err != nil {
		switch {
		case errors.Is(err, backup.ErrDownloadRemote):
			return c.AbortBadRequest(err.Error())
		case errors.Is(err, backup.ErrNoBackupFile):
			return c.AbortBadRequest("backup has no downloadable artifact")
		default:
			return c.AbortInternalServerError("failed to read backup", err)
		}
	}
	defer func() { _ = rc.Close() }()

	h.record(c, db.WorkspaceID, "backup.download", b.ID)
	c.SetHeader("Content-Type", "application/gzip")
	c.SetHeader("Content-Disposition", `attachment; filename="`+filename+`"`)
	if size > 0 {
		c.SetHeader("Content-Length", strconv.FormatInt(size, 10))
	}
	w := c.Response()
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
	return nil
}

func (h *BackupHandler) ListSchedules(c *okapi.Context) error {
	db, err := h.loadDB(c)
	if err != nil {
		return c.AbortNotFound("database not found")
	}
	schedules, err := h.repo.ListSchedulesByDatabase(db.ID)
	if err != nil {
		return c.AbortInternalServerError("failed to list schedules", err)
	}
	return ok(c, schedules)
}

func (h *BackupHandler) CreateSchedule(c *okapi.Context, req *CreateScheduleRequest) error {
	db, err := h.loadDB(c)
	if err != nil {
		return c.AbortNotFound("database not found")
	}

	if err := cronpkg.ValidateSpec(req.Body.Cron); err != nil {
		return c.AbortBadRequest("invalid cron expression")
	}
	s := &models.BackupSchedule{
		WorkspaceID: db.WorkspaceID, DatabaseID: db.ID,
		Cron: req.Body.Cron, Destination: "workspace", Enabled: true,
		MaxBackups: req.Body.MaxBackups, RetentionDays: req.Body.RetentionDays,
	}
	if err := h.repo.CreateSchedule(s); err != nil {
		return c.AbortInternalServerError("failed to create schedule", err)
	}
	h.cron.Register(*s)
	h.record(c, db.WorkspaceID, "backup.schedule_create", s.ID)
	return created(c, s)
}

func (h *BackupHandler) DeleteSchedule(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	id, err := strconv.Atoi(c.Param("scheduleID"))
	if err != nil || id <= 0 {
		return c.AbortBadRequest("invalid schedule id")
	}
	s, err := h.repo.FindScheduleInWorkspace(wsID, uint(id))
	if err != nil {
		return c.AbortNotFound("schedule not found")
	}
	if s.ManagedBy != "" {
		return c.AbortConflict("this schedule is declared in a manifest; remove the backup block there instead")
	}
	h.cron.Unregister(s.ID)
	if err := h.repo.DeleteSchedule(s.ID); err != nil {
		return c.AbortInternalServerError("failed to delete schedule", err)
	}
	h.record(c, wsID, "backup.schedule_delete", s.ID)
	return message(c, "schedule deleted")
}

func (h *BackupHandler) loadDB(c *okapi.Context) (*models.Database, error) {
	id, err := strconv.Atoi(c.Param("dbID"))
	if err != nil || id <= 0 {
		return nil, errors.New("invalid database id")
	}
	return h.dbs.FindDatabaseInWorkspace(middlewares.WorkspaceID(c), uint(id))
}

func (h *BackupHandler) instanceFor(db *models.Database) (*models.DatabaseInstance, error) {
	return h.dbs.FindByID(db.InstanceID)
}

func (h *BackupHandler) loadBackup(c *okapi.Context, workspaceID uint) (*models.Backup, error) {
	id, err := strconv.Atoi(c.Param("backupID"))
	if err != nil || id <= 0 {
		return nil, errors.New("invalid backup id")
	}
	return h.repo.FindInWorkspace(workspaceID, uint(id))
}

func (h *BackupHandler) record(c *okapi.Context, wsID uint, action string, id uint) {
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{ActorID: &actor, WorkspaceID: &wsID, Action: action, TargetType: "backup", TargetID: strconv.Itoa(int(id)), IP: c.RealIP()})
}
