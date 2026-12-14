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

package routes

import (
	"net/http"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/dto"
	"github.com/miabi-io/miabi/internal/handlers"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/backup"
)

func (r *Router) volumeBackupRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Volume Backups", Description: "Back up and restore volume data to S3 (volume-bkup)."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/volumes/{volumeID}/backups"
	const schedules = "/{workspace}/volumes/{volumeID}/backup-schedules"

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/volumes/{volumeID}/restores",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.volumeBackup.Restores,
			Summary:     "List the volume's recent restores, newest first",
			Response:    &dto.Response[[]models.Restore]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/status",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.volumeBackup.Status,
			Summary:     "Whether volume backups are configured (S3)",
			Response:    &dto.Response[handlers.VolumeBackupStatus]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.volumeBackup.List,
			Summary:     "List volume backups",
			Response:    &dto.Response[[]models.VolumeBackup]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.volumeBackup.Run,
			Summary:     "Back up a volume to S3",
			Response:    &dto.Response[models.VolumeBackup]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base + "/{backupID}/restore",
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       r.h.volumeBackup.Restore,
			Summary:       "Restore a volume from a backup",
			Response:      &dto.Response[models.Restore]{},
			DefaultStatus: http.StatusAccepted,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{backupID}/logs/download",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.volumeBackup.LogsDownload,
			Summary:     "Download a volume-backup run's full logs",
			Options:     []okapi.RouteOption{okapi.DocResponseDescription(200, "Plain-text log file download (may be gzip Content-Encoded)")},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{backupID}/verify",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.volumeBackup.Verify,
			Summary:     "Verify a volume backup against the bucket",
			Response:    &dto.Response[backup.VerifyResult]{},
		},
		{
			Method:      http.MethodPatch,
			Path:        base + "/{backupID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.volumeBackup.Update),
			Request:     &handlers.UpdateVolumeBackupRequest{},
			Summary:     "Pin or unpin a volume recovery point",
			Response:    &dto.Response[models.VolumeBackup]{},
		},
		{
			Method:      http.MethodGet,
			Path:        schedules,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.volumeBackup.ListSchedules,
			Summary:     "List a volume's recovery-point schedules",
			Response:    &dto.Response[[]models.VolumeBackupSchedule]{},
		},
		{
			Method:      http.MethodPost,
			Path:        schedules,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.volumeBackup.CreateSchedule),
			Request:     &handlers.VolumeBackupScheduleRequest{},
			Summary:     "Schedule volume recovery points (Enterprise)",
			Response:    &dto.Response[models.VolumeBackupSchedule]{},
		},
		{
			Method:      http.MethodPut,
			Path:        schedules + "/{scheduleID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.volumeBackup.UpdateSchedule),
			Request:     &handlers.VolumeBackupScheduleRequest{},
			Summary:     "Update a volume recovery-point schedule (Enterprise)",
			Response:    &dto.Response[models.VolumeBackupSchedule]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        schedules + "/{scheduleID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.volumeBackup.DeleteSchedule,
			Summary:     "Delete a volume recovery-point schedule",
			Response:    &dto.Response[handlers.BackupDeleteResult]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{backupID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.volumeBackup.Delete,
			Summary:     "Delete a volume backup",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}
