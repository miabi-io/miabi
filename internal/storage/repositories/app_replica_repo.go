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

package repositories

import (
	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/gorm"
)

type AppReplicaRepository struct{ db *gorm.DB }

func NewAppReplicaRepository(db *gorm.DB) *AppReplicaRepository { return &AppReplicaRepository{db: db} }

func (r *AppReplicaRepository) Create(rep *models.AppReplica) error { return r.db.Create(rep).Error }

// Set writes only the named columns, so two writers of one row never undo each other's fields.
func (r *AppReplicaRepository) Set(id uint, cols map[string]any) error {
	return r.db.Model(&models.AppReplica{}).Where("id = ?", id).Updates(cols).Error
}

func (r *AppReplicaRepository) Delete(id uint) error {
	return r.db.Delete(&models.AppReplica{}, id).Error
}

func (r *AppReplicaRepository) FindInApp(appID, id uint) (*models.AppReplica, error) {
	var rep models.AppReplica
	if err := r.db.Where("application_id = ? AND id = ?", appID, id).First(&rep).Error; err != nil {
		return nil, err
	}
	return &rep, nil
}

func (r *AppReplicaRepository) list(where string, args ...any) ([]models.AppReplica, error) {
	var out []models.AppReplica
	err := r.db.Where(where, args...).Order("application_id, canary, slot, id").Find(&out).Error
	return out, err
}

// ListByApp includes replicas that are being removed.
func (r *AppReplicaRepository) ListByApp(appID uint) ([]models.AppReplica, error) {
	return r.list("application_id = ?", appID)
}

func (r *AppReplicaRepository) ListByDeployment(deploymentID uint) ([]models.AppReplica, error) {
	return r.list("deployment_id = ?", deploymentID)
}

func (r *AppReplicaRepository) ListByApps(appIDs []uint) ([]models.AppReplica, error) {
	if len(appIDs) == 0 {
		return nil, nil
	}
	return r.list("application_id IN ?", appIDs)
}

// ExistsUID tells a container that lost its row from one still tracked.
func (r *AppReplicaRepository) ExistsUID(uid string) (bool, error) {
	var n int64
	err := r.db.Model(&models.AppReplica{}).Where("uid = ?", uid).Count(&n).Error
	return n > 0, err
}

// ManagedAppIDs are the apps the replica reconciler owns: those with replica rows or a live replicated release.
func (r *AppReplicaRepository) ManagedAppIDs() ([]uint, error) {
	var ids []uint
	err := r.db.Raw(`SELECT application_id FROM app_replicas
		UNION SELECT r.application_id FROM releases r WHERE r.active = ? AND r.replicated = ?`, true, true).Scan(&ids).Error
	return ids, err
}

// NodeCommitment is what is promised on one node.
type NodeCommitment struct {
	ServerID uint
	CPU      int64
	Mem      int64
}

// Reservations sums what every running replica of any app reserves, per node.
func (r *AppReplicaRepository) Reservations() ([]NodeCommitment, error) {
	var out []NodeCommitment
	err := r.db.Raw(`SELECT ar.server_id AS server_id, COALESCE(SUM(a.nano_cpus),0) AS cpu, COALESCE(SUM(a.memory_bytes),0) AS mem
		FROM app_replicas ar JOIN applications a ON a.id = ar.application_id
		WHERE ar.server_id IS NOT NULL AND ar.desired_state = ? GROUP BY ar.server_id`, models.ReplicaDesiredRunning).Scan(&out).Error
	return out, err
}

// SingleLimits sums the limits of single-container apps and databases, per node.
func (r *AppReplicaRepository) SingleLimits() ([]NodeCommitment, error) {
	var out []NodeCommitment
	err := r.db.Raw(`SELECT server_id, COALESCE(SUM(nano_cpus),0) AS cpu, COALESCE(SUM(memory_bytes),0) AS mem FROM (
		SELECT server_id, nano_cpus, memory_bytes FROM applications WHERE runtime_kind <> ? AND replicas <= 1
		UNION ALL SELECT server_id, nano_cpus, memory_bytes FROM database_instances) c GROUP BY server_id`, models.RuntimeService).Scan(&out).Error
	return out, err
}
