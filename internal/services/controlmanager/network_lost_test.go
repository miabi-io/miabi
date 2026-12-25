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
	"errors"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/drift"
	"github.com/miabi-io/miabi/internal/models"
)

const attachTimeout = "failed to set up container networking: Could not attach to network d3ct: context deadline exceeded"

// networkLost leaves app 7's container, and database 7's, down after a restart that could not join the network.
func networkLost(t *testing.T) (*harness, *enforcement, *startingEngine, *deferred) {
	t.Helper()
	h, e, eng, d := stoppedHarness(t, false)
	eng.containers = []docker.Container{
		{ID: "c7", State: "exited", ExitCode: 137, StartError: attachTimeout},
		{ID: "d7", State: "exited", ExitCode: 137, StartError: attachTimeout},
	}
	eng.volumes = []docker.Volume{{Name: "db-data", CreatedAt: "2026-09-01T10:00:00Z"}}
	h.databases.rows = []models.DatabaseInstance{{
		ID: 7, WorkspaceID: 1, Name: "main", ServerID: 3, Status: models.DBStatusRunning, ContainerID: "d7",
		VolumeName: "db-data", VolumeEngineCreatedAt: "2026-09-01T10:00:00Z",
	}}
	return h, e, eng, d
}

func (h *harness) attempt(key string) attempt {
	h.svc.mu.Lock()
	defer h.svc.mu.Unlock()
	if a := h.svc.attempts[key]; a != nil {
		return *a
	}
	return attempt{}
}

func TestContainersThatLostTheirNetworkAreStartedAgain(t *testing.T) {
	h, e, eng, d := networkLost(t)
	st := h.confirm(t)
	if len(st.Findings) != 2 {
		t.Fatalf("findings = %+v; want the app and the database", st.Findings)
	}
	for _, f := range st.Findings {
		if f.Class != drift.ClassStartFailed || f.Action != drift.ActionStart {
			t.Errorf("finding = %+v; want start_failed with a start", f)
		}
	}
	if len(eng.starts) != 2 || len(e.redeploy.calls) != 0 {
		t.Fatalf("starts = %v, redeploys = %v; both start without opting in, neither is redeployed", eng.starts, e.redeploy.calls)
	}
	var app, database bool
	for _, ev := range h.events.events {
		if ev.typ == models.EventReconcileStarted {
			app = app || ev.appID == 7 && ev.databaseID == 0
			database = database || ev.databaseID == 7 && ev.appID == 0
		}
	}
	if !app || !database {
		t.Errorf("events = %+v; each start belongs on its own timeline", h.events.events)
	}
	targets := map[string]bool{}
	for _, entry := range e.audit.entries {
		targets[entry.Action] = true
	}
	if !targets["application.reconcile.start"] || !targets["database.reconcile.start"] {
		t.Errorf("audit = %v", targets)
	}
	d.run()
	if st := h.sweep(t); len(st.Findings) != 0 {
		t.Fatalf("findings = %+v; running again settles both", st.Findings)
	}
}

func TestALongNetworkOutageNeverOpensTheBreaker(t *testing.T) {
	h, _, eng, _ := networkLost(t)
	eng.startErr = errors.New("Error response from daemon: " + attachTimeout)
	h.confirm(t)
	if len(eng.starts) != 1 {
		t.Fatalf("starts = %v; one unanswered start says enough about the node for this sweep", eng.starts)
	}
	for range 120 {
		h.sweep(t)
	}
	if a := h.attempt(appKey(7)); a.breakerOpen || a.failures != 0 {
		t.Fatalf("attempt = %+v after two hours; an outage is not the app's failure", a)
	}

	eng.startErr, eng.starts = nil, nil
	back := h.now
	for len(eng.starts) < 2 {
		h.sweep(t)
		if h.now.Sub(back) > networkRetryMax+2*time.Minute {
			t.Fatalf("starts = %v; want both within %s of the network returning", eng.starts, networkRetryMax)
		}
	}
}

func TestANetworkThatIsGoneOpensTheBreaker(t *testing.T) {
	h, _, eng, _ := networkLost(t)
	eng.startErr = docker.ErrNotFound
	h.confirm(t)
	for range 60 {
		h.sweep(t)
	}
	if a := h.attempt(appKey(7)); !a.breakerOpen {
		t.Fatalf("attempt = %+v; a deleted network never comes back by itself", a)
	}
}

func TestObserveOnlyReportsALostNetwork(t *testing.T) {
	h, _, eng, _ := networkLost(t)
	h.settings["control_manager_mode"] = string(ModeObserve)
	st := h.confirm(t)
	if len(st.Findings) != 2 || len(eng.starts) != 0 {
		t.Fatalf("findings = %d, starts = %v; observe reports and never acts", len(st.Findings), eng.starts)
	}
	res, err := h.svc.Restore(t.Context(), nil, Actor{UserID: 1, Name: "admin"})
	if err != nil || len(res) != 2 || len(eng.starts) != 2 {
		t.Fatalf("restore = %+v, %v, starts = %v; an admin can start both", res, err, eng.starts)
	}
}

func TestDatabaseIsNotStartedWithoutItsData(t *testing.T) {
	h, _, eng, _ := networkLost(t)
	eng.volumes = nil
	h.confirm(t)
	for _, id := range eng.starts {
		if id == "d7" {
			t.Fatal("the engine would initialize a new database on an empty volume")
		}
	}
	if len(eng.starts) != 1 {
		t.Errorf("starts = %v; app 7 does not depend on database 7's volume", eng.starts)
	}
}

func TestDatabaseContainersAreOnlyWatchedForALostNetwork(t *testing.T) {
	for name, tc := range map[string]struct {
		status    models.DBStatus
		container *docker.Container
	}{
		"stopped by hand":   {models.DBStatusRunning, &docker.Container{ID: "d7", State: "exited"}},
		"removed":           {models.DBStatusRunning, nil},
		"stopped by Miabi":  {models.DBStatusStopped, &docker.Container{ID: "d7", State: "exited", StartError: attachTimeout}},
		"being provisioned": {models.DBStatusProvisioning, &docker.Container{ID: "d7", State: "exited", StartError: attachTimeout}},
		"port conflict": {models.DBStatusRunning, &docker.Container{ID: "d7", State: "exited",
			StartError: "failed to set up container networking: driver failed programming external connectivity: port is already allocated"}},
	} {
		h, _, eng, _ := networkLost(t)
		*h.apps = nil
		eng.containers = nil
		if tc.container != nil {
			eng.containers = []docker.Container{*tc.container}
		}
		h.databases.rows[0].Status = tc.status
		if st := h.confirm(t); len(st.Findings) != 0 || len(eng.starts) != 0 {
			t.Errorf("%s: findings = %+v, starts = %v", name, st.Findings, eng.starts)
		}
	}
}
