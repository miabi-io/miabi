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
	"errors"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

func TestCheckHostMountsAsksForTheRightTier(t *testing.T) {
	errRevoked := errors.New("revoked")
	var gotElevated *bool
	b := &runtimeBuilder{hostMounts: func(_ uint, elevated bool) error { gotElevated = &elevated; return errRevoked }}

	plain := &models.Application{WorkspaceID: 2, Mounts: []models.AppMount{{DockerName: "mb-vol-2-data", Path: "/data"}}}
	if err := b.checkHostMounts(plain); err != nil || gotElevated != nil {
		t.Fatalf("named volumes only: err=%v, guard called=%v", err, gotElevated != nil)
	}

	hostPath := &models.Application{WorkspaceID: 2, Mounts: []models.AppMount{{HostPath: "/mnt/nas", Path: "/nas"}}}
	if err := b.checkHostMounts(hostPath); !errors.Is(err, errRevoked) || *gotElevated {
		t.Fatalf("host path: err=%v elevated=%v, want the guard's error at the normal tier", err, *gotElevated)
	}

	socket := &models.Application{WorkspaceID: 2, Mounts: []models.AppMount{{HostPreset: "docker-socket"}}}
	if err := b.checkHostMounts(socket); !errors.Is(err, errRevoked) || !*gotElevated {
		t.Fatalf("docker socket: err=%v elevated=%v, want the elevated tier", err, *gotElevated)
	}
}
