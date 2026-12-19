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

package cluster

import (
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

func TestCountAllowanceNodes(t *testing.T) {
	servers := []models.Server{
		{Name: "control-plane", IsLocal: true, Status: models.ServerStatusOnline},
		{Name: "standalone", Status: models.ServerStatusOnline},
		{Name: "swarm-active", Status: models.ServerStatusOnline, InSwarm: true, SwarmAvailability: "active"},
		{Name: "swarm-drained", Status: models.ServerStatusOnline, InSwarm: true, SwarmAvailability: "drain"},
		{Name: "swarm-paused", Status: models.ServerStatusOnline, InSwarm: true, SwarmAvailability: "pause"},
		{Name: "cordoned", Status: models.ServerStatusOnline, Cordoned: true},
		{Name: "offline", Status: models.ServerStatusOffline},
	}
	if got := CountAllowanceNodes(servers); got != 2 {
		t.Errorf("CountAllowanceNodes = %d, want 2 (standalone, active swarm node)", got)
	}
}
