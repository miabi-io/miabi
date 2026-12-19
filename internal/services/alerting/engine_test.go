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

package alerting

import (
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/eventbus"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type fakeMembers struct{ m []models.WorkspaceMember }

func (f fakeMembers) ListMembers(uint) ([]models.WorkspaceMember, error) { return f.m, nil }

type fakeNamer struct{}

func (fakeNamer) AppName(uint) string { return "web" }

type fakeBus struct{ pushes map[string]int }

func (b *fakeBus) Publish(topic string, _ eventbus.Event) { b.pushes[topic]++ }

func newEngineDB(t *testing.T) (*Engine, *repositories.AlertRepository, *repositories.NotificationInboxRepository, *fakeBus) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.Alert{}, &models.Notification{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// The active-alert uniqueness (mirrors the Postgres partial index).
	if err := db.Exec(
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_alert_active_dedup ON alerts (workspace_id, dedup_key) WHERE state IN ('firing','acknowledged')`).Error; err != nil {
		t.Fatalf("index: %v", err)
	}
	alerts := repositories.NewAlertRepository(db)
	inbox := repositories.NewNotificationInboxRepository(db)
	members := fakeMembers{m: []models.WorkspaceMember{
		{UserID: 7, Role: models.WorkspaceRoleDeveloper},
		{UserID: 9, Role: models.WorkspaceRoleViewer}, // below MinRole (developer) → excluded
	}}
	bus := &fakeBus{pushes: map[string]int{}}
	eng := NewEngine(alerts, inbox, members, fakeNamer{}, bus, NewMemoryCounter(nil))
	return eng, alerts, inbox, bus
}

func die(ws, app uint) *models.AppEvent {
	return &models.AppEvent{WorkspaceID: ws, ApplicationID: app, Type: models.EventContainerDied, Severity: models.SeverityError, Message: "exited 137"}
}

// 40 die events must collapse to one alert and one unread notification; healthy auto-resolves to one "recovered".
func TestCrashLoopThesis(t *testing.T) {
	eng, alerts, inbox, bus := newEngineDB(t)

	for i := 0; i < 40; i++ {
		eng.OnEvent(die(1, 42))
	}

	// Exactly one active alert for the crash-loop condition.
	active, err := alerts.ListByWorkspace(1, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 1 {
		t.Fatalf("want 1 active alert, got %d", len(active))
	}
	a := active[0]
	if a.DedupKey != "crashloop:app:42" || a.Severity != models.AlertCritical {
		t.Fatalf("wrong alert: %+v", a)
	}
	// Threshold 5 → first fire at the 5th die, folds 6..40 → count 36.
	if a.Count != 36 {
		t.Fatalf("alert count = %d, want 36", a.Count)
	}

	// The viewer is below MinRole and gets none.
	ns, err := inbox.ListByUser(7, 0, false, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(ns) != 1 || ns[0].ReadAt != nil {
		t.Fatalf("developer inbox: want 1 unread, got %d (%+v)", len(ns), ns)
	}
	if vn, _ := inbox.ListByUser(9, 0, false, 0, 100); len(vn) != 0 {
		t.Fatalf("viewer should get nothing, got %d", len(vn))
	}
	if c, _ := inbox.UnreadCount(7); c != 1 {
		t.Fatalf("unread count = %d, want 1", c)
	}

	eng.OnEvent(&models.AppEvent{WorkspaceID: 1, ApplicationID: 42, Type: models.EventContainerHealth, Severity: models.SeverityInfo, Message: "healthy"})

	if act, _ := alerts.ListByWorkspace(1, true, 0); len(act) != 0 {
		t.Fatalf("alert should be resolved, %d still active", len(act))
	}
	ns, _ = inbox.ListByUser(7, 0, false, 0, 100)
	if len(ns) != 1 {
		t.Fatalf("still want exactly 1 notification after resolve, got %d", len(ns))
	}
	if ns[0].ReadAt != nil {
		t.Fatalf("recovered notification should be unread (re-surfaced)")
	}
	if ns[0].Title != "Recovered — web" {
		t.Fatalf("recovered title = %q", ns[0].Title)
	}
	// SSE pushed the developer's topic (fire + resolve), never the viewer's.
	if bus.pushes[NotificationTopic(7)] == 0 {
		t.Fatal("expected SSE pushes to the developer")
	}
	if bus.pushes[NotificationTopic(9)] != 0 {
		t.Fatal("viewer must never be pushed")
	}
}

func TestReFireNotSpam(t *testing.T) {
	eng, alerts, inbox, _ := newEngineDB(t)
	unhealthy := &models.AppEvent{WorkspaceID: 1, ApplicationID: 5, Type: models.EventContainerHealth, Severity: models.SeverityWarning}
	healthy := &models.AppEvent{WorkspaceID: 1, ApplicationID: 5, Type: models.EventContainerHealth, Severity: models.SeverityInfo}

	eng.OnEvent(unhealthy)
	eng.OnEvent(healthy)
	eng.OnEvent(unhealthy)

	// One active alert again (the re-fire created a fresh one after resolve).
	act, _ := alerts.ListByWorkspace(1, true, 0)
	if len(act) != 1 || act[0].DedupKey != "unhealthy:app:5" {
		t.Fatalf("want 1 active unhealthy alert, got %+v", act)
	}
	// Upsert per user+alert, a new row for the re-fired alert: 2 total, never a tally.
	ns, _ := inbox.ListByUser(7, 0, false, 0, 100)
	if len(ns) == 0 || len(ns) > 2 {
		t.Fatalf("want 1-2 notifications, got %d", len(ns))
	}
}

func TestDeletingAnAppClosesItsAlerts(t *testing.T) {
	eng, alerts, inbox, _ := newEngineDB(t)
	for range 5 {
		eng.OnEvent(die(1, 42))
	}
	eng.OnEvent(&models.AppEvent{WorkspaceID: 1, ApplicationID: 42, Type: models.EventDriftDetected, Metadata: map[string]string{"kind": "container"}})
	for range 5 {
		eng.OnEvent(die(1, 43))
	}
	if act, _ := alerts.ListByWorkspace(1, true, 0); len(act) != 3 {
		t.Fatalf("want 3 active alerts before the delete, got %d", len(act))
	}
	var ids []uint
	for _, n := range mustList(t, inbox) {
		ids = append(ids, n.ID)
	}
	if err := inbox.MarkRead(7, ids); err != nil {
		t.Fatal(err)
	}

	eng.OnEvent(&models.AppEvent{WorkspaceID: 1, ApplicationID: 42, Type: models.EventAppDeleted, Message: "Application deleted"})

	act, _ := alerts.ListByWorkspace(1, true, 0)
	if len(act) != 1 || act[0].SubjectRef != "app:43" {
		t.Fatalf("active = %+v; only the other app's alert may stay open", act)
	}
	closed := 0
	for _, n := range mustList(t, inbox) {
		if strings.HasPrefix(n.Title, "Closed — ") {
			closed++
			if n.ReadAt == nil {
				t.Errorf("%q was resurfaced; closing after a delete the user made is not news", n.Title)
			}
		}
	}
	if closed != 2 {
		t.Fatalf("closed notifications = %d, want 2", closed)
	}
}

func mustList(t *testing.T, inbox *repositories.NotificationInboxRepository) []models.Notification {
	t.Helper()
	ns, err := inbox.ListByUser(7, 0, false, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

func TestAFailureAfterTheDeleteOpensNoAlert(t *testing.T) {
	eng, alerts, _, _ := newEngineDB(t)
	eng.SetAppGone(func(id uint) bool { return id == 42 })
	eng.OnEvent(&models.AppEvent{WorkspaceID: 1, ApplicationID: 42, Type: models.EventDeployFailed, Severity: models.SeverityError})
	for range 5 {
		eng.OnEvent(die(1, 42))
	}
	eng.OnEvent(&models.AppEvent{WorkspaceID: 1, ApplicationID: 43, Type: models.EventDeployFailed, Severity: models.SeverityError})
	act, _ := alerts.ListByWorkspace(1, true, 0)
	if len(act) != 1 || act[0].SubjectRef != "app:43" {
		t.Fatalf("active = %+v; only the live app may alert", act)
	}
}
