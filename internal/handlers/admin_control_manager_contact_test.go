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

package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/drift"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/controlmanager"
)

func stoppedFinding() controlmanager.FindingDetail {
	code := 137
	return controlmanager.FindingDetail{
		Finding: controlmanager.Finding{
			Item: drift.Item{Class: drift.ClassStopped, Kind: "container", Name: "go-example", OwnerKind: drift.OwnerApp, OwnerID: 18},
			Key:  "app:18", WorkspaceID: 3,
		},
		StoppedAt: "2026-12-18T19:00:00Z",
		ExitCode:  &code,
	}
}

func TestOwnerNoticeForAStoppedApp(t *testing.T) {
	n := ownerNotice(stoppedFinding(), "Was this on purpose?")
	if n.SubjectLink != "/apps/18" || n.Severity != models.AlertWarning {
		t.Fatalf("notice = %+v; want a warning linking to the app", n)
	}
	for _, want := range []string{"stopped outside Miabi", "18 Dec 2026 at 19:00 UTC", "exit code 137", "Was this on purpose?"} {
		if !strings.Contains(n.Title+" "+n.Body, want) {
			t.Errorf("notice %q / %q lacks %q", n.Title, n.Body, want)
		}
	}
}

func TestOwnerNoticeLeavesTheNoteOutWhenEmpty(t *testing.T) {
	if n := ownerNotice(stoppedFinding(), ""); strings.Contains(n.Body, "Message from") {
		t.Fatalf("body = %q; no note was written", n.Body)
	}
}

type fakeHistory struct {
	gotActions []string
	gotTarget  string
	gotID      string
	entries    []models.AuditLog
}

func (f *fakeHistory) ListByTarget(actions []string, targetType, targetID string, _ int) ([]models.AuditLog, error) {
	f.gotActions, f.gotTarget, f.gotID = actions, targetType, targetID
	return f.entries, nil
}

func TestFindingHistoryNamesWhoActed(t *testing.T) {
	hist := &fakeHistory{entries: []models.AuditLog{
		{Action: "application.reconcile.start", CreatedAt: time.Now(), Metadata: map[string]any{"actor": "admin", "reason": "stopped"}},
		{Action: "application.reconcile.breaker_open", CreatedAt: time.Now(), Metadata: map[string]any{"actor": "control-manager", "error": "queue down"}},
	}}
	h := &AdminControlManagerHandler{history: hist}
	got := h.findingHistory(stoppedFinding().Finding)
	if hist.gotTarget != "application" || hist.gotID != "18" || len(hist.gotActions) != len(reconcileActions) {
		t.Fatalf("query = %s %s %v; want the app's reconcile actions", hist.gotTarget, hist.gotID, hist.gotActions)
	}
	if len(got) != 2 || got[0].Action != "start" || got[0].Actor != "admin" || got[1].Actor != "control manager" || got[1].Detail != "queue down" {
		t.Fatalf("history = %+v", got)
	}
}

func TestGatewayHistoryIsFiledUnderItsNode(t *testing.T) {
	target, id, ok := auditTarget(controlmanager.Finding{Item: drift.Item{Kind: "gateway", OwnerKind: "node", OwnerID: 2}})
	if !ok || target != "node" || id != "2" {
		t.Fatalf("target = %s %s %v; want node 2", target, id, ok)
	}
}
