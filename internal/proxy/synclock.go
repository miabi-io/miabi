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

package proxy

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/jkaninda/logger"
)

// Workspaces share a fixed set of locks: a lock file per workspace could never be removed safely.
const syncLockSlots = 32

// LockWorkspace also takes a file lock, because a split-out worker process writes the same directory.
func (g *Goma) LockWorkspace(workspaceID uint) func() {
	slot := workspaceID % syncLockSlots
	g.locks[slot].Lock()
	release, err := g.lockSlotFile(slot)
	if err != nil {
		logger.Warn("proxy: file lock unavailable; syncing without it", "workspace", workspaceID, "error", err)
		return g.locks[slot].Unlock
	}
	return func() {
		release()
		g.locks[slot].Unlock()
	}
}

func (g *Goma) lockSlotFile(slot uint) (func(), error) {
	if err := os.MkdirAll(g.dir, 0o755); err != nil {
		return nil, err
	}
	return lockFile(filepath.Join(g.dir, fmt.Sprintf(".mb-sync-%d.lock", slot)))
}
