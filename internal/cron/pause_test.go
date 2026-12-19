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

package cron

import "testing"

func TestPauseGateHoldsOnlyPausableKinds(t *testing.T) {
	m := NewManager(nil, nil, nil, nil, nil)
	paused := true
	m.SetPauseGate(func() bool { return paused })
	ran := map[string]int{}
	for _, kind := range []string{"backup", "telemetry"} {
		if err := m.RegisterTask(kind, 1, kind, "@every 1h", func() error { ran[kind]++; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	m.run(taskKey("backup", 1), false, func() error { ran["backup"]++; return nil })
	m.run(taskKey("telemetry", 1), false, func() error { ran["telemetry"]++; return nil })
	if ran["backup"] != 0 || ran["telemetry"] != 1 {
		t.Fatalf("ran = %v, want only telemetry", ran)
	}
	for _, js := range m.Snapshot() {
		if js.Kind == "backup" && (js.SkippedAt == nil || !js.Paused) {
			t.Errorf("backup status = %+v, want skipped and paused", js)
		}
		if js.Kind == "telemetry" && js.Paused {
			t.Error("telemetry reported as paused")
		}
	}
	paused = false
	m.run(taskKey("backup", 1), false, func() error { ran["backup"]++; return nil })
	if ran["backup"] != 1 {
		t.Fatal("backup still held after the gate lifted")
	}
}
