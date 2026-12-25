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

package controlmanager

import (
	"testing"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/metrics"
)

func (h *harness) counts() metrics.ControlManagerDrift {
	h.svc.mu.Lock()
	defer h.svc.mu.Unlock()
	return h.svc.countsLocked()
}

func TestDriftCountsKeepContainerClassesApart(t *testing.T) {
	for name, tc := range map[string]struct {
		app  []docker.Container
		want metrics.ControlManagerDrift
	}{
		"missing":      {nil, metrics.ControlManagerDrift{MissingContainers: 1}},
		"stopped":      {[]docker.Container{{ID: "c7", State: "exited"}}, metrics.ControlManagerDrift{StoppedContainers: 1}},
		"start failed": {[]docker.Container{{ID: "c7", State: "exited", StartError: attachTimeout}}, metrics.ControlManagerDrift{StartFailedContainers: 1}},
	} {
		t.Run(name, func(t *testing.T) {
			h, _, eng, _ := stoppedHarness(t, false)
			h.settings["control_manager_mode"] = string(ModeObserve)
			eng.containers = tc.app
			h.confirm(t)
			if got := h.counts(); got != tc.want {
				t.Errorf("counts = %+v, want %+v", got, tc.want)
			}
		})
	}
}
