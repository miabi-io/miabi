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
	"testing"
	"time"
)

// Two managers on one directory stand in for the server and a split-out worker.
func TestLockWorkspaceExcludesOtherProcesses(t *testing.T) {
	dir := t.TempDir()
	server, worker := NewGoma(dir), NewGoma(dir)

	unlock := server.LockWorkspace(3)
	got := make(chan func(), 1)
	go func() { got <- worker.LockWorkspace(3) }()

	worker.LockWorkspace(4)()
	select {
	case <-got:
		t.Fatal("the same workspace was locked twice")
	case <-time.After(100 * time.Millisecond):
	}

	unlock()
	select {
	case release := <-got:
		release()
	case <-time.After(5 * time.Second):
		t.Fatal("the lock was not handed over after release")
	}
}

func TestLockWorkspaceWithoutFileLock(t *testing.T) {
	g := NewGoma("/dev/null/not-a-directory")
	g.LockWorkspace(3)()
	g.LockWorkspace(3)()
}
