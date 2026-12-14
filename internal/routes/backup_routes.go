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

func (r *Router) backupRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Backups", Description: "Database backups and schedules (pg-bkup/mysql-bkup/mongodb-bkup/libsql-bkup)."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/databases/{databaseID}/databases/{dbID}/backups"
	const sched = "/{workspace}/databases/{databaseID}/databases/{dbID}/backup-schedules"
	// Sets span every database on the instance, so they hang off the instance.
	const sets = "/{workspace}/databases/{databaseID}/backup-sets"
	const setSched = "/{workspace}/databases/{databaseID}/backup-set-schedules"

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/databases/{databaseID}/restores",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.backup.Restores,
			Summary:     "List the instance's recent restores (database and recovery point), newest first",
			Response:    &dto.Response[[]models.Restore]{},
		},
		{
			Method:      http.MethodGet,
			Path:        sets,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.backup.ListSets,
			Summary:     "List an instance's backup sets (recovery points)",
			Response:    &dto.Response[handlers.BackupSetsResponse]{},
		},
		{
			Method:        http.MethodPost,
			Path:          sets,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.backup.RunSet),
			Summary:       "Back up every database on the instance as one recovery point",
			Request:       &handlers.RunBackupSetRequest{},
			Response:      &dto.Response[models.DatabaseBackupSet]{},
			DefaultStatus: http.StatusAccepted,
		},
		{
			Method:      http.MethodDelete,
			Path:        sets + "/{setID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.backup.DeleteSet,
			Summary:     "Delete a backup set and its artifacts",
			Response:    &dto.Response[handlers.BackupDeleteResult]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/backup-sets/discover",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.backup.DiscoverSets,
			Summary:     "List the recovery points in the workspace's bucket, including unknown ones",
			Response:    &dto.Response[[]backup.DiscoveredSet]{},
		},
		{
			Method:      http.MethodPost,
			Path:        sets + "/adopt",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.backup.AdoptSet),
			Summary:     "Adopt a recovery point found in the bucket into this instance's history",
			Request:     &handlers.AdoptSetRequest{},
			Response:    &dto.Response[backup.AdoptResult]{},
		},
		{
			Method:        http.MethodPost,
			Path:          sets + "/{setID}/restore",
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.backup.RestoreSet),
			Summary:       "Restore every database in a recovery point",
			Request:       &handlers.RestoreSetRequest{},
			Response:      &dto.Response[models.Restore]{},
			DefaultStatus: http.StatusAccepted,
		},
		{
			Method:      http.MethodPost,
			Path:        sets + "/{setID}/verify",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.backup.VerifySet,
			Summary:     "Re-check a recovery point against the bucket",
			Response:    &dto.Response[backup.VerifyResult]{},
		},
		{
			Method:      http.MethodGet,
			Path:        sets + "/{setID}/recovery-kit",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.backup.RecoveryKit,
			Summary:     "Download instructions for restoring a recovery point without Miabi",
			Options:     []okapi.RouteOption{okapi.DocResponseDescription(200, "Markdown file download (text/markdown attachment) with the recovery instructions")},
		},
		{
			Method:      http.MethodGet,
			Path:        setSched,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.backup.ListSetSchedules,
			Summary:     "List an instance's recovery-point schedules",
			Response:    &dto.Response[[]models.DatabaseBackupSetSchedule]{},
		},
		{
			Method:      http.MethodPost,
			Path:        setSched,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.backup.CreateSetSchedule),
			Summary:     "Schedule recovery points for the instance",
			Request:     &handlers.SetScheduleRequest{},
			Response:    &dto.Response[models.DatabaseBackupSetSchedule]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        setSched + "/{scheduleID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.backup.DeleteSetSchedule,
			Summary:     "Delete a recovery-point schedule",
			Response:    &dto.Response[handlers.BackupDeleteResult]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.backup.List,
			Summary:     "List backups",
			Response:    &dto.Response[[]models.Backup]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.backup.Run),
			Summary:       "Run a manual backup (local or s3)",
			Request:       &handlers.RunBackupRequest{},
			Response:      &dto.Response[models.Backup]{},
			DefaultStatus: http.StatusAccepted,
		},
		{
			Method:      http.MethodPatch,
			Path:        base + "/{backupID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.backup.Update),
			Summary:     "Edit a backup's comment and retention pin",
			Request:     &handlers.UpdateBackupRequest{},
			Response:    &dto.Response[models.Backup]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base + "/{backupID}/restore",
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.backup.Restore),
			Summary:       "Restore from a backup",
			Request:       &handlers.RestoreRequest{},
			Response:      &dto.Response[models.Restore]{},
			DefaultStatus: http.StatusAccepted,
		},
		{
			Method:        http.MethodPost,
			Path:          "/{workspace}/databases/{databaseID}/databases/{dbID}/restore-file",
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       r.h.backup.RestoreFile,
			Summary:       "Restore from an uploaded dump (multipart: file, method)",
			Response:      &dto.Response[models.Restore]{},
			DefaultStatus: http.StatusAccepted,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{backupID}/download",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.backup.Download,
			Summary:     "Download a local backup artifact",
			Options:     []okapi.RouteOption{okapi.DocResponseDescription(200, "Backup artifact file download (application/gzip attachment)")},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{backupID}/logs/download",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.backup.LogsDownload,
			Summary:     "Download a backup run's full logs",
			Options:     []okapi.RouteOption{okapi.DocResponseDescription(200, "Plain-text log file download (may be gzip Content-Encoded)")},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{backupID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.backup.Delete,
			Summary:     "Delete a backup",
			Response:    &dto.Response[dto.MessageData]{},
		},

		{
			Method:      http.MethodGet,
			Path:        sched,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.backup.ListSchedules,
			Summary:     "List backup schedules",
			Response:    &dto.Response[[]models.BackupSchedule]{},
		},
		{
			Method:        http.MethodPost,
			Path:          sched,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.backup.CreateSchedule),
			Summary:       "Create a backup schedule",
			Request:       &handlers.CreateScheduleRequest{},
			Response:      &dto.Response[models.BackupSchedule]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodDelete,
			Path:        sched + "/{scheduleID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.backup.DeleteSchedule,
			Summary:     "Delete a backup schedule",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}
