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

package maintenance

import (
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/gorm"
)

type QueueStats struct {
	Name    string `json:"name"`
	Pending int    `json:"pending"`
	Active  int    `json:"active"`
	Paused  bool   `json:"paused"`
	// Held reports whether maintenance with paused work holds this queue.
	Held bool `json:"held"`
}

type QueueInspector interface {
	Queues() ([]QueueStats, error)
}

type Preflight struct {
	Deployments         int64        `json:"deployments_in_flight"`
	PipelineRuns        int64        `json:"pipeline_runs_in_flight"`
	Backups             int64        `json:"backups_in_flight"`
	PlatformBackups     int64        `json:"platform_backups_in_flight"`
	WorkspaceBundles    int64        `json:"workspace_bundles_in_flight"`
	LocationMigrations  int64        `json:"location_migrations_in_flight"`
	LastPlatformBackup  *time.Time   `json:"last_platform_backup_at"`
	NodesTotal          int64        `json:"nodes_total"`
	NodesOnline         int64        `json:"nodes_online"`
	RunnersTotal        int64        `json:"runners_total"`
	RunnersOnline       int64        `json:"runners_online"`
	Queues              []QueueStats `json:"queues"`
	QueuesUnavailable   bool         `json:"queues_unavailable,omitempty"`
	PlatformBackupStale bool         `json:"platform_backup_stale"`
}

// A platform backup older than this is flagged before maintenance that may need a restore.
const staleBackupAfter = 24 * time.Hour

func BuildPreflight(db *gorm.DB, queues QueueInspector, now time.Time) (*Preflight, error) {
	p := &Preflight{}
	inFlight := []models.BackupStatus{models.BackupPending, models.BackupRunning}
	counts := []struct {
		model any
		where string
		args  []any
		into  *int64
	}{
		{&models.Deployment{}, "status IN ?", []any{[]models.DeploymentStatus{models.DeploymentPending, models.DeploymentBuilding, models.DeploymentDeploying, models.DeploymentCanary}}, &p.Deployments},
		{&models.PipelineRun{}, "status IN ?", []any{[]models.PipelineRunStatus{models.PipelineRunPending, models.PipelineRunRunning}}, &p.PipelineRuns},
		{&models.Backup{}, "status IN ?", []any{inFlight}, &p.Backups},
		{&models.PlatformBackup{}, "status IN ?", []any{inFlight}, &p.PlatformBackups},
		{&models.WorkspaceBundle{}, "status IN ?", []any{inFlight}, &p.WorkspaceBundles},
		{&models.LocationMigration{}, "status IN ?", []any{[]models.MigrationStatus{models.MigrationRunning, models.MigrationAwaitingCutover}}, &p.LocationMigrations},
		{&models.Server{}, "is_local = ?", []any{false}, &p.NodesTotal},
		{&models.Server{}, "is_local = ? AND status = ?", []any{false, models.ServerStatusOnline}, &p.NodesOnline},
		{&models.Runner{}, "1 = 1", nil, &p.RunnersTotal},
		{&models.Runner{}, "status = ?", []any{models.RunnerStatusOnline}, &p.RunnersOnline},
	}
	for _, c := range counts {
		if err := db.Model(c.model).Where(c.where, c.args...).Count(c.into).Error; err != nil {
			return nil, err
		}
	}
	var last models.PlatformBackup
	err := db.Where("status = ? AND finished_at IS NOT NULL", models.BackupCompleted).Order("finished_at DESC").Limit(1).Find(&last).Error
	if err != nil {
		return nil, err
	}
	if last.ID != 0 {
		p.LastPlatformBackup = last.FinishedAt
	}
	p.PlatformBackupStale = p.LastPlatformBackup == nil || now.Sub(*p.LastPlatformBackup) > staleBackupAfter
	if queues != nil {
		q, err := queues.Queues()
		if err != nil {
			p.QueuesUnavailable = true
		} else {
			p.Queues = q
		}
	}
	return p, nil
}
