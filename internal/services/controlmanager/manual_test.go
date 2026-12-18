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
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/settings"
)

var admin = Actor{UserID: 42, Name: "jonas"}

func observing(h *harness) *enforcement {
	e := h.enforcing()
	h.settings[settings.KeyControlManagerMode] = string(ModeObserve)
	return e
}

func TestRestoreRefusesBeforeAnySweep(t *testing.T) {
	h := newHarness()
	observing(h)
	if _, err := h.svc.Restore(context.Background(), nil, admin); !errors.Is(err, ErrNoSweep) {
		t.Fatalf("err = %v; a standby control plane has no findings to act on", err)
	}
}

// Observe mode only stops the automatic path: a person may still act.
func TestRestoreRedeploysInObserveModeSignedByTheAdmin(t *testing.T) {
	h := newHarness()
	e := observing(h)
	*h.apps = fakeApps{containerApp(7, 3)}
	h.nodes.engines[3] = &fakeEngine{}
	h.releases[7] = "c7"
	h.confirm(t)
	if len(e.redeploy.calls) != 0 {
		t.Fatalf("calls = %+v; observe mode acts on nothing by itself", e.redeploy.calls)
	}

	res, err := h.svc.Restore(context.Background(), []string{appKey(7)}, admin)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Outcome != OutcomeStarted || res[0].Action != "redeploy" || res[0].DeploymentID == 0 {
		t.Fatalf("results = %+v; want one started redeploy", res)
	}
	if len(e.redeploy.calls) != 1 || e.redeploy.calls[0].serverID != 3 {
		t.Fatalf("calls = %+v; want app 7 redeployed in place on node 3", e.redeploy.calls)
	}
	a := e.audit.entries[0]
	if a.ActorID == nil || *a.ActorID != admin.UserID || a.Metadata["actor"] != admin.Name || a.Metadata["trigger"] != TriggerManual {
		t.Fatalf("audit = %+v; want it signed by the admin as a manual restore", a)
	}
	if h.countEvents(models.EventReconcileRedeploy) != 1 {
		t.Fatalf("events = %v; want one reconcile.redeploy on the app's timeline", h.events.events)
	}
}

func TestRestoreAllActsOnlyOnConfirmedRecommendedActions(t *testing.T) {
	h := newHarness()
	e := observing(h)
	*h.apps = fakeApps{containerApp(7, 3), containerApp(8, 3)}
	h.nodes.engines[3] = &fakeEngine{}
	h.releases[7], h.releases[8] = "c7", "c8"
	h.confirm(t)

	res, err := h.svc.Restore(context.Background(), nil, admin)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || len(e.redeploy.calls) != 2 {
		t.Fatalf("results = %+v, calls = %+v; want both missing apps redeployed", res, e.redeploy.calls)
	}
}

func TestRestoreSkipsAnAppAlreadyDeploying(t *testing.T) {
	h := newHarness()
	e := observing(h)
	*h.apps = fakeApps{containerApp(7, 3)}
	h.nodes.engines[3] = &fakeEngine{}
	h.releases[7] = "c7"
	h.confirm(t)
	h.deploys.inProgress = []uint{7}

	res, _ := h.svc.Restore(context.Background(), []string{appKey(7)}, admin)
	if len(res) != 1 || res[0].Outcome != OutcomeRefused || !strings.Contains(res[0].Reason, "deployment") || len(e.redeploy.calls) != 0 {
		t.Fatalf("results = %+v; a queued deploy must not get a second one, and must say so", res)
	}
}

func TestRestoreRefusesUnconfirmedAndUnknownFindings(t *testing.T) {
	h := newHarness()
	e := observing(h)
	*h.apps = fakeApps{containerApp(7, 3)}
	h.nodes.engines[3] = &fakeEngine{}
	h.releases[7] = "c7"
	h.sweep(t)

	res, _ := h.svc.Restore(context.Background(), []string{appKey(7), appKey(99)}, admin)
	if len(res) != 2 || res[0].Outcome != OutcomeRefused || res[1].Outcome != OutcomeRefused || len(e.redeploy.calls) != 0 {
		t.Fatalf("results = %+v; want both refused", res)
	}
}

// Restore-all never touches lost data, even when asked by name.
func TestRestoreNeverActsOnLostData(t *testing.T) {
	h := newHarness()
	e := observing(h)
	appVolume(h, 7, 3, "mb-vol-1-data", "2026-09-01T10:00:00Z")
	h.nodes.engines[1].containers = nil
	st := h.confirm(t)

	var keys []string
	for _, f := range st.Findings {
		keys = append(keys, f.Key)
	}
	res, _ := h.svc.Restore(context.Background(), keys, admin)
	for _, r := range res {
		if r.Outcome == OutcomeStarted {
			t.Fatalf("results = %+v; an app whose data is gone must not be started", res)
		}
	}
	if len(e.redeploy.calls) != 0 {
		t.Fatalf("calls = %+v", e.redeploy.calls)
	}
}

// A person looked at it, so an open breaker no longer holds the restore back.
func TestRestoreClosesTheBreaker(t *testing.T) {
	h := newHarness()
	e := h.enforcing()
	e.redeploy.err = errors.New("the queue is down")
	*h.apps = fakeApps{containerApp(7, 1)}
	h.releases[7] = "c7"
	for range 64 {
		h.sweep(t)
	}
	e.redeploy.err = nil
	calls := len(e.redeploy.calls)

	res, _ := h.svc.Restore(context.Background(), []string{appKey(7)}, admin)
	if len(res) != 1 || res[0].Outcome != OutcomeStarted || len(e.redeploy.calls) != calls+1 {
		t.Fatalf("results = %+v; want the restore to go through an open breaker", res)
	}
	if st := h.svc.Status(); st.Findings[0].BreakerOpen {
		t.Fatalf("finding = %+v; want the breaker closed", st.Findings[0])
	}
}

// Stopped outside Miabi without opt-in: restore-all leaves it, the row action starts it.
func TestRestoreStartsAStoppedContainerOnlyWhenNamed(t *testing.T) {
	h, _, eng, _ := stoppedHarness(t, false)
	h.settings[settings.KeyControlManagerMode] = string(ModeObserve)
	h.confirm(t)

	res, _ := h.svc.Restore(context.Background(), nil, admin)
	if len(res) != 0 || len(eng.starts) != 0 {
		t.Fatalf("results = %+v; restore-all must not start what may have been stopped on purpose", res)
	}
	res, _ = h.svc.Restore(context.Background(), []string{appKey(7)}, admin)
	if len(res) != 1 || res[0].Outcome != OutcomeStarted || res[0].Action != "start" || len(eng.starts) != 1 {
		t.Fatalf("results = %+v, starts = %v; want it started by name", res, eng.starts)
	}
}

func TestDetailReportsWhenAStoppedContainerExited(t *testing.T) {
	h, _, eng, _ := stoppedHarness(t, false)
	h.settings[settings.KeyControlManagerMode] = string(ModeObserve)
	eng.containers[0].FinishedAt = "2026-12-18T19:00:00Z"
	eng.containers[0].ExitCode = 137
	h.confirm(t)

	d, err := h.svc.Detail(context.Background(), appKey(7))
	if err != nil {
		t.Fatal(err)
	}
	if d.StoppedAt != "2026-12-18T19:00:00Z" || d.ExitCode == nil || *d.ExitCode != 137 {
		t.Fatalf("detail = %+v; want the engine's stop time and exit code", d)
	}
	if !d.Restorable || d.RefusedReason != "" {
		t.Fatalf("detail = %+v; a person may start a container stopped outside Miabi", d)
	}
}

func TestDetailSaysWhyLostDataCannotBeRestored(t *testing.T) {
	h := newHarness()
	observing(h)
	appVolume(h, 7, 3, "mb-vol-1-data", "2026-09-01T10:00:00Z")
	h.nodes.engines[1].containers = nil
	st := h.confirm(t)

	for _, f := range st.Findings {
		if f.Kind != kindVolume {
			continue
		}
		d, err := h.svc.Detail(context.Background(), f.Key)
		if err != nil {
			t.Fatal(err)
		}
		if d.Restorable || d.RefusedReason == "" {
			t.Fatalf("detail = %+v; lost data is never restored from here", d)
		}
		return
	}
	t.Fatal("no volume finding")
}

func TestDetailOfAResolvedFinding(t *testing.T) {
	h := newHarness()
	observing(h)
	h.sweep(t)
	if _, err := h.svc.Detail(context.Background(), appKey(7)); !errors.Is(err, ErrFindingGone) {
		t.Fatalf("err = %v; want ErrFindingGone", err)
	}
}
