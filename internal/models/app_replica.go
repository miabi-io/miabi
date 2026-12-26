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

package models

import "time"

type ReplicaDesiredState string

const (
	ReplicaDesiredRunning  ReplicaDesiredState = "running"
	ReplicaDesiredShutdown ReplicaDesiredState = "shutdown"
)

type ReplicaState string

const (
	ReplicaPending   ReplicaState = "pending"
	ReplicaAssigned  ReplicaState = "assigned"
	ReplicaStarting  ReplicaState = "starting"
	ReplicaRunning   ReplicaState = "running"
	ReplicaUnhealthy ReplicaState = "unhealthy"
	ReplicaFailed    ReplicaState = "failed"
	ReplicaLost      ReplicaState = "lost"
	ReplicaStopped   ReplicaState = "stopped"
)

// AppReplica is one container of an app that Miabi places itself; its UID is stamped on the container.
type AppReplica struct {
	UIDModel
	ID            uint `json:"id" gorm:"primaryKey"`
	WorkspaceID   uint `json:"workspace_id" gorm:"index;not null"`
	ApplicationID uint `json:"application_id" gorm:"index;not null"`
	// Not the release: that row is created only after the deployment's containers are up.
	DeploymentID uint `json:"deployment_id" gorm:"index;not null"`
	Slot         int  `json:"slot" gorm:"not null"`
	// Nil until placed, because server 0 means the local node elsewhere.
	ServerID     *uint               `json:"server_id" gorm:"index"`
	ContainerID  string              `json:"container_id,omitempty"`
	Alias        string              `json:"alias,omitempty"`
	DesiredState ReplicaDesiredState `json:"desired_state" gorm:"size:16;not null;default:running"`
	State        ReplicaState        `json:"state" gorm:"size:16;not null;default:pending"`
	Message      string              `json:"message,omitempty"`
	Restarts     int                 `json:"restarts" gorm:"not null;default:0"`
	LastExitCode *int                `json:"last_exit_code,omitempty"`
	CreatedAt    time.Time           `json:"created_at"`
	UpdatedAt    time.Time           `json:"updated_at"`
}
