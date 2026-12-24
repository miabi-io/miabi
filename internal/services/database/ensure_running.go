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
	"fmt"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
)

// A queued rebuild may pull the engine image on a busy worker first.
const startWait = 5 * time.Minute

var ErrNotRunning = errors.New("the database server is not running")

// EnsureRunning starts an instance that is down and waits for its engine; release puts a stopped one back to stopped.
func (s *Service) EnsureRunning(ctx context.Context, inst *models.DatabaseInstance) (started bool, release func(), err error) {
	release = func() {}
	if _, err := s.dockerFor(inst); err != nil {
		return false, release, fmt.Errorf("%w and its node cannot be reached: %w", ErrNotRunning, err)
	}
	if s.LiveStatus(ctx, inst).Running {
		return false, release, nil
	}
	wasStopped := inst.Status == models.DBStatusStopped
	if err := s.Start(ctx, inst); err != nil {
		return false, release, fmt.Errorf("%w and could not be started: %w", ErrNotRunning, err)
	}
	if wasStopped {
		release = func() { s.stopAgain(inst.WorkspaceID, inst.ID) }
	}
	if err := s.waitStarted(ctx, inst); err != nil {
		release()
		return false, func() {}, fmt.Errorf("%w and did not come up when started: %w", ErrNotRunning, err)
	}
	return true, release, nil
}

func (s *Service) waitStarted(ctx context.Context, inst *models.DatabaseInstance) error {
	deadline := time.Now().Add(startWait)
	for inst.Status == models.DBStatusProvisioning {
		if time.Now().After(deadline) {
			return fmt.Errorf("still being rebuilt after %s", startWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
		cur, err := s.repo.FindInWorkspace(inst.WorkspaceID, inst.ID)
		if err != nil {
			return err
		}
		*inst = *cur
	}
	if inst.Status == models.DBStatusFailed {
		return errors.New("its container could not be rebuilt")
	}
	switch inst.Engine {
	case models.DBEngineLibSQL:
		return s.waitLibsqlReady(ctx, inst)
	case models.DBEngineRedis:
		return nil
	}
	return s.waitReady(ctx, inst)
}

// Reloaded because a rebuild replaced the container, and on its own context so a cancelled run still cleans up.
func (s *Service) stopAgain(workspaceID, id uint) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	inst, err := s.repo.FindInWorkspace(workspaceID, id)
	if err == nil {
		err = s.Stop(ctx, inst)
	}
	if err != nil {
		logger.Warn("could not stop a database started for an export", "instance", id, "error", err)
	}
}
