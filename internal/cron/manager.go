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

// Package cron is a recurring-task scheduler keyed by "kind:id" strings so sources share one loop without collisions.
package cron

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/backup"
	"github.com/miabi-io/miabi/internal/services/backupsettings"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"github.com/robfig/cron/v3"
)

// JobStatus is a point-in-time snapshot of a scheduled task for the admin UI.
type JobStatus struct {
	Kind      string     `json:"kind"` // backup | cronjob
	ID        uint       `json:"id"`   // source-specific id (schedule / cronjob)
	Name      string     `json:"name"`
	Schedule  string     `json:"schedule"`
	Running   bool       `json:"running"`
	LastRunAt *time.Time `json:"last_run_at"`
	LastError string     `json:"last_error,omitempty"`
	NextRunAt *time.Time `json:"next_run_at"`
	// SkippedAt is the last time a run was held back by platform maintenance.
	SkippedAt *time.Time `json:"skipped_at,omitempty"`
	Paused    bool       `json:"paused,omitempty"`
}

type jobState struct {
	kind      string
	id        uint
	name      string
	schedule  string
	running   bool
	lastRunAt *time.Time
	lastError string
	skippedAt *time.Time
}

type Manager struct {
	c        *cron.Cron
	backups  *backup.Service
	dbs      *repositories.DatabaseRepository
	sched    *repositories.BackupRepository
	sets     *repositories.DatabaseBackupSetRepository
	settings *backupsettings.Service
	leader   Leader
	setGate  func() error
	volumes  VolumeScheduler
	paused   func() bool

	mu      sync.Mutex
	entries map[string]cron.EntryID
	state   map[string]*jobState
}

func NewManager(backups *backup.Service, dbs *repositories.DatabaseRepository, sched *repositories.BackupRepository, sets *repositories.DatabaseBackupSetRepository, settings *backupsettings.Service) *Manager {
	m := &Manager{
		// A job slower than its interval (e.g. a large backup) never overlaps itself.
		c:        cron.New(cron.WithChain(cron.SkipIfStillRunning(cron.DefaultLogger))),
		backups:  backups,
		dbs:      dbs,
		sched:    sched,
		sets:     sets,
		settings: settings,
		entries:  make(map[string]cron.EntryID),
		state:    make(map[string]*jobState),
	}

	if backups != nil && sets != nil {
		backups.SetSetRepository(sets)
	}
	return m
}

func (m *Manager) SetRecoveryPointGate(fn func() error) { m.setGate = fn }

// PausableKinds are the tasks that change workloads or data; maintenance with paused work holds them back.
var PausableKinds = map[string]bool{
	"backup": true, "backup-set": true, "volume-backup": true, "platform-backup": true,
	"gitops_sync": true, "registry_gc": true, "registry_retention": true, "image_gc": true,
	"pipeline": true, "cronjob": true, "control-manager": true, "key_rotate": true,
}

// SetPauseGate holds back PausableKinds while fn reports true.
func (m *Manager) SetPauseGate(fn func() bool) { m.paused = fn }

func (m *Manager) workPaused() bool { return m.paused != nil && m.paused() }

// VolumeScheduler runs volume recovery-point schedules. Satisfied by *volumebackup.Service.
type VolumeScheduler interface {
	ListEnabledSchedules() ([]models.VolumeBackupSchedule, error)
	RunSchedule(ctx context.Context, workspaceID, scheduleID uint) error
}

// A setter because the volume service is built after the manager; robfig/cron allows adding while running.
func (m *Manager) SetVolumeBackups(v VolumeScheduler) {
	m.volumes = v
	if v == nil {
		return
	}
	schedules, err := v.ListEnabledSchedules()
	if err != nil {
		logger.Error("failed to load volume backup schedules", "error", err)
		return
	}
	for _, s := range schedules {
		m.RegisterVolumeBackup(s)
	}
	logger.Info("volume backup schedules loaded", "count", len(schedules))
}

// RegisterVolumeBackup adds (or replaces) a volume recovery-point schedule.
func (m *Manager) RegisterVolumeBackup(s models.VolumeBackupSchedule) {
	id, ws, volID := s.ID, s.WorkspaceID, s.VolumeID
	name := fmt.Sprintf("Recovery point: volume #%d", volID)
	if err := m.RegisterTask("volume-backup", id, name, s.Cron, func() error { return m.runVolumeBackup(id, ws) }); err != nil {
		logger.Error("invalid volume backup cron", "schedule", s.ID, "cron", s.Cron, "error", err)
	}
}

// UnregisterVolumeBackup removes a volume recovery-point schedule from the running cron.
func (m *Manager) UnregisterVolumeBackup(scheduleID uint) {
	m.UnregisterTask("volume-backup", scheduleID)
}

func (m *Manager) runVolumeBackup(scheduleID, workspaceID uint) error {
	if m.volumes == nil {
		return fmt.Errorf("volume backups are not wired")
	}
	// An expired licence stops new recovery points, never restores of existing ones.
	if m.setGate != nil {
		if err := m.setGate(); err != nil {
			return err
		}
	}
	return m.volumes.RunSchedule(context.Background(), workspaceID, scheduleID)
}

// Leader reports whether this process leads the control plane. Satisfied by *leader.Elector.
type Leader interface {
	Leading() bool
}

// SetLeader runs tasks only while l leads; local tasks always run, and without a leader every task runs.
func (m *Manager) SetLeader(l Leader) { m.leader = l }

// Leading reports whether this process runs leader-only tasks: true without a leader, as every task runs then.
func (m *Manager) Leading() bool { return m.leader == nil || m.leader.Leading() }

// Snapshot returns the current status of every registered task.
func (m *Manager) Snapshot() []JobStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]JobStatus, 0, len(m.state))
	paused := m.workPaused()
	for key, st := range m.state {
		js := JobStatus{
			Kind:      st.kind,
			ID:        st.id,
			Name:      st.name,
			Schedule:  st.schedule,
			Running:   st.running,
			LastRunAt: st.lastRunAt,
			LastError: st.lastError,
			SkippedAt: st.skippedAt,
			Paused:    paused && PausableKinds[st.kind],
		}
		if entryID, ok := m.entries[key]; ok {
			if next := m.c.Entry(entryID).Next; !next.IsZero() {
				n := next
				js.NextRunAt = &n
			}
		}
		out = append(out, js)
	}
	return out
}

func (m *Manager) RegisterTask(kind string, id uint, name, schedule string, fn func() error) error {
	return m.register(kind, id, name, schedule, false, fn)
}

// RegisterLocalTask runs regardless of leadership, for tasks touching only this process's state (e.g. tunnels).
func (m *Manager) RegisterLocalTask(kind string, id uint, name, schedule string, fn func() error) error {
	return m.register(kind, id, name, schedule, true, fn)
}

func (m *Manager) register(kind string, id uint, name, schedule string, local bool, fn func() error) error {
	key := taskKey(kind, id)
	m.UnregisterTask(kind, id)
	entryID, err := m.c.AddFunc(schedule, func() { m.run(key, local, fn) })
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.entries[key] = entryID
	m.state[key] = &jobState{kind: kind, id: id, name: name, schedule: schedule}
	m.mu.Unlock()
	return nil
}

// UnregisterTask removes a task from the running cron.
func (m *Manager) UnregisterTask(kind string, id uint) {
	key := taskKey(kind, id)
	m.mu.Lock()
	defer m.mu.Unlock()
	if entryID, ok := m.entries[key]; ok {
		m.c.Remove(entryID)
		delete(m.entries, key)
	}
	delete(m.state, key)
}

func taskKey(kind string, id uint) string { return fmt.Sprintf("%s:%d", kind, id) }

func ValidateSpec(spec string) error {
	_, err := cron.ParseStandard(spec)
	return err
}

func (m *Manager) run(key string, local bool, fn func() error) {
	if !local && m.leader != nil && !m.leader.Leading() {
		return
	}
	if m.workPaused() && PausableKinds[kindOf(key)] {
		m.markSkipped(key)
		logger.Info("scheduled task skipped: platform maintenance", "task", key)
		return
	}
	m.setRunning(key, true)
	err := fn()
	if err != nil {
		logger.Error("scheduled task failed", "task", key, "error", err)
	}
	m.finish(key, err)
}

func kindOf(key string) string {
	if i := strings.LastIndexByte(key, ':'); i >= 0 {
		return key[:i]
	}
	return key
}

func (m *Manager) markSkipped(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if st, ok := m.state[key]; ok {
		now := time.Now()
		st.skippedAt = &now
	}
}

func (m *Manager) setRunning(key string, running bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if st, ok := m.state[key]; ok {
		st.running = running
	}
}

func (m *Manager) finish(key string, runErr error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.state[key]
	if !ok {
		return
	}
	now := time.Now()
	st.running = false
	st.lastRunAt = &now
	if runErr != nil {
		st.lastError = runErr.Error()
	} else {
		st.lastError = ""
	}
}

// Start loads all enabled schedules and begins the cron loop.
func (m *Manager) Start() {
	schedules, err := m.sched.ListEnabledSchedules()
	if err != nil {
		logger.Error("failed to load backup schedules", "error", err)
	}
	for _, s := range schedules {
		m.Register(s)
	}
	var setSchedules []models.DatabaseBackupSetSchedule
	if m.sets != nil {
		if setSchedules, err = m.sets.ListEnabledSchedules(); err != nil {
			logger.Error("failed to load backup set schedules", "error", err)
		}
		for _, s := range setSchedules {
			m.RegisterSet(s)
		}
	}
	m.c.Start()
	logger.Info("scheduler started", "backup_schedules", len(schedules), "backup_set_schedules", len(setSchedules))
}

// Stop halts the cron loop.
func (m *Manager) Stop() {
	if m.c != nil {
		m.c.Stop()
	}
}

// Register adds (or replaces) a backup schedule in the running cron.
func (m *Manager) Register(s models.BackupSchedule) {
	id, ws, dbID := s.ID, s.WorkspaceID, s.DatabaseID
	name := fmt.Sprintf("Backup: database #%d", s.DatabaseID)
	if err := m.RegisterTask("backup", id, name, s.Cron, func() error { return m.runBackup(id, ws, dbID) }); err != nil {
		logger.Error("invalid backup cron", "schedule", s.ID, "cron", s.Cron, "error", err)
	}
}

// Unregister removes a backup schedule from the running cron.
func (m *Manager) Unregister(scheduleID uint) { m.UnregisterTask("backup", scheduleID) }

// RegisterSet adds (or replaces) an instance-level recovery-point schedule.
func (m *Manager) RegisterSet(s models.DatabaseBackupSetSchedule) {
	id, ws, instID := s.ID, s.WorkspaceID, s.InstanceID
	name := fmt.Sprintf("Recovery point: instance #%d", s.InstanceID)
	if err := m.RegisterTask("backup-set", id, name, s.Cron, func() error { return m.runBackupSet(id, ws, instID) }); err != nil {
		logger.Error("invalid backup set cron", "schedule", s.ID, "cron", s.Cron, "error", err)
	}
}

// UnregisterSet removes a recovery-point schedule from the running cron.
func (m *Manager) UnregisterSet(scheduleID uint) { m.UnregisterTask("backup-set", scheduleID) }

func (m *Manager) runBackupSet(scheduleID, workspaceID, instanceID uint) error {
	if m.setGate != nil {
		if err := m.setGate(); err != nil {
			return err
		}
	}
	inst, err := m.dbs.FindInWorkspace(workspaceID, instanceID)
	if err != nil {
		return fmt.Errorf("instance not found: %w", err)
	}
	sched, err := m.sets.FindScheduleInWorkspace(workspaceID, scheduleID)
	if err != nil {
		return fmt.Errorf("schedule not found: %w", err)
	}
	dest := m.destinationFor(workspaceID)
	if sched.RequireEncryption && dest.GPGPassphrase == "" && dest.AgeRecipients == "" {
		return fmt.Errorf("recovery point skipped: the schedule requires encryption, but the workspace has no backup encryption configured")
	}
	set, err := m.backups.RunSet(context.Background(), inst, backup.SetOptions{
		Trigger: "scheduled", Concurrency: sched.Concurrency,
	}, dest)
	if err != nil {
		return err
	}
	now := time.Now()
	sched.LastRunAt = &now
	_ = m.sets.UpdateSchedule(sched)

	// Prune only after a completed set, or a failed run could retire a good recovery point for a broken one.
	if set.Status == models.BackupCompleted && (sched.MaxSets > 0 || sched.RetentionDays > 0) {
		if _, perr := m.backups.PruneSets(context.Background(), instanceID, sched.MaxSets, sched.RetentionDays); perr != nil {
			logger.Error("prune backup sets", "instance", instanceID, "error", perr)
		}
	}
	if set.Status != models.BackupCompleted {
		return fmt.Errorf("recovery point %s failed: %s", set.Ref, set.Error)
	}
	return nil
}

func (m *Manager) runBackup(scheduleID, workspaceID, databaseID uint) error {
	db, err := m.dbs.FindDatabaseInWorkspace(workspaceID, databaseID)
	if err != nil {
		return fmt.Errorf("database not found: %w", err)
	}
	inst, err := m.dbs.FindByID(db.InstanceID)
	if err != nil {
		return fmt.Errorf("instance not found: %w", err)
	}
	sched, err := m.sched.FindScheduleInWorkspace(workspaceID, scheduleID)
	if err != nil {
		return fmt.Errorf("schedule not found: %w", err)
	}
	if _, err := m.backups.Run(context.Background(), inst, db, backup.RunOptions{Trigger: "scheduled"}, m.destinationFor(workspaceID)); err != nil {
		return err
	}
	now := time.Now()
	sched.LastRunAt = &now
	_ = m.sched.UpdateSchedule(sched)
	// Enforce retention for this database after a successful run.
	if sched.MaxBackups > 0 || sched.RetentionDays > 0 {
		_, _ = m.backups.Prune(context.Background(), databaseID, sched.MaxBackups, sched.RetentionDays)
	}
	return nil
}

func (m *Manager) destinationFor(workspaceID uint) backup.Destination {
	if m.settings != nil {
		if dest, err := m.settings.DatabaseDestination(workspaceID); err == nil {
			return dest
		}
	}
	return backup.Destination{Type: "local"}
}
