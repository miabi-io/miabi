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

package worker

import (
	"fmt"
	"strings"
	"time"

	"github.com/miabi-io/miabi/internal/models"
)

type DatabaseSource interface {
	ListByWorkspace(workspaceID uint) ([]models.DatabaseInstance, error)
	ListDatabasesByWorkspace(workspaceID uint) ([]models.Database, error)
}

const (
	databaseWait         = 10 * time.Minute
	databaseWaitInterval = 5 * time.Second
)

// SetDatabases makes a deploy wait for a database it uses that is still being created; nil deploys at once.
func (h *DeployHandler) SetDatabases(src DatabaseSource) { h.databases = src }

// pendingDatabase names a database the app uses that cannot take its connections yet, or "".
func (h *DeployHandler) pendingDatabase(app *models.Application, dep *models.Deployment) string {
	if h.databases == nil || time.Since(dep.CreatedAt) > databaseWait {
		return ""
	}
	instances, err := h.databases.ListByWorkspace(app.WorkspaceID)
	if err != nil {
		return ""
	}
	logical, err := h.databases.ListDatabasesByWorkspace(app.WorkspaceID)
	if err != nil {
		return ""
	}
	// Its age bounds the wait: a database whose creation failed can stay "provisioning" for good.
	fresh := func(s models.DBStatus, since time.Time) bool {
		return s == models.DBStatusProvisioning && time.Since(since) < databaseWait
	}
	pending, attached, hosts := map[uint]string{}, map[uint]bool{}, map[uint]string{}
	for i := range logical {
		d := &logical[i]
		if fresh(d.Status, d.CreatedAt) {
			pending[d.InstanceID] = d.Name
		}
		if d.ApplicationID != nil && *d.ApplicationID == app.ID {
			attached[d.InstanceID] = true
		}
	}
	for i := range instances {
		inst := &instances[i]
		hosts[inst.ID] = inst.Host
		if fresh(inst.Status, inst.UpdatedAt) {
			pending[inst.ID] = inst.Name
		}
	}
	if len(pending) == 0 {
		return ""
	}
	// An apply links the database only after queuing the deploy, so the env is what tells who uses it.
	env, err := h.buildEnv(app, managedRun{})
	if err != nil {
		return ""
	}
	joined := strings.Join(env, "\n")
	for id, name := range pending {
		if attached[id] || (hosts[id] != "" && strings.Contains(joined, hosts[id])) {
			return name
		}
	}
	return ""
}

// Re-queued rather than waited for: provisioning may need the worker slot this deploy would hold.
func (h *DeployHandler) deferForDatabase(app *models.Application, dep *models.Deployment, name string) error {
	if dep.Logs == "" {
		h.log(dep, fmt.Sprintf("waiting for database %q to be ready", name))
	}
	return h.producer.EnqueueDeployIn(dep.ID, app.ServerID, databaseWaitInterval)
}
