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

package database

import (
	"context"
	"errors"
	"testing"

	"github.com/miabi-io/miabi/internal/datavolume"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
)

func TestEnsureRunningSaysWhyADatabaseCannotBeDumped(t *testing.T) {
	offline := &Service{clients: fakeClients{local: 1}}
	if _, _, err := offline.EnsureRunning(context.Background(), &models.DatabaseInstance{ServerID: 2, Status: models.DBStatusRunning}); !errors.Is(err, ErrNotRunning) {
		t.Errorf("offline node: err = %v; want ErrNotRunning", err)
	}

	lost := &Service{clients: guardClients{1: guardEngine{volumes: map[string]docker.Volume{}}}}
	inst := guardedInstance()
	inst.ContainerID = ""
	started, release, err := lost.EnsureRunning(context.Background(), inst)
	if started || !errors.Is(err, ErrNotRunning) || !errors.Is(err, datavolume.ErrLost) {
		t.Errorf("lost volume: started = %v, err = %v; want ErrNotRunning wrapping datavolume.ErrLost", started, err)
	}
	release()
	if inst.Status != models.DBStatusStopped {
		t.Errorf("status = %q; want it untouched", inst.Status)
	}
}
