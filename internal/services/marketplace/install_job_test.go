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

package marketplace

import (
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

func TestPendingDatabases(t *testing.T) {
	const newInst, reused = 1, 2
	cases := []struct {
		name      string
		instIDs   []uint
		instances map[uint]models.DBStatus
		dbs       map[uint]*models.Database
		want      databaseWait
	}{
		{
			name:      "instance still coming up",
			instIDs:   []uint{newInst},
			instances: map[uint]models.DBStatus{newInst: models.DBStatusProvisioning},
			dbs:       map[uint]*models.Database{10: {ID: 10, InstanceID: newInst, Status: models.DBStatusProvisioning}},
			want:      databaseWait{instances: 1, instanceID: newInst},
		},
		{
			name:      "instance running before its role exists",
			instIDs:   []uint{newInst},
			instances: map[uint]models.DBStatus{newInst: models.DBStatusRunning},
			dbs:       map[uint]*models.Database{10: {ID: 10, InstanceID: newInst, Status: models.DBStatusProvisioning}},
			want:      databaseWait{roles: 1},
		},
		{
			name:      "role created",
			instIDs:   []uint{newInst},
			instances: map[uint]models.DBStatus{newInst: models.DBStatusRunning},
			dbs:       map[uint]*models.Database{10: {ID: 10, InstanceID: newInst, Status: models.DBStatusRunning}},
		},
		{
			name:      "reused instance still provisioning",
			instances: map[uint]models.DBStatus{reused: models.DBStatusProvisioning},
			dbs:       map[uint]*models.Database{10: {ID: 10, InstanceID: reused, Status: models.DBStatusProvisioning}},
			want:      databaseWait{instances: 1, instanceID: reused},
		},
		{
			name:      "failed instance is not waited on",
			instIDs:   []uint{newInst},
			instances: map[uint]models.DBStatus{newInst: models.DBStatusFailed},
			dbs:       map[uint]*models.Database{10: {ID: 10, InstanceID: newInst, Status: models.DBStatusProvisioning}},
		},
		{
			name:      "instance without logical databases",
			instIDs:   []uint{newInst},
			instances: map[uint]models.DBStatus{newInst: models.DBStatusRunning},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			logical := make([]*models.Database, 0, len(c.dbs))
			for _, d := range c.dbs {
				logical = append(logical, &models.Database{ID: d.ID})
			}
			instance := func(id uint) (models.DBStatus, bool) {
				st, ok := c.instances[id]
				return st, ok
			}
			db := func(id uint) (*models.Database, bool) {
				d, ok := c.dbs[id]
				return d, ok
			}
			if got := pendingDatabases(c.instIDs, logical, instance, db); got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}
