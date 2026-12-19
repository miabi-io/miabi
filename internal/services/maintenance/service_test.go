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

package maintenance

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type fakeQueues struct{ paused map[string]bool }

func (f *fakeQueues) PauseQueue(n string) error   { f.paused[n] = true; return nil }
func (f *fakeQueues) UnpauseQueue(n string) error { f.paused[n] = false; return nil }

type fakeAnnouncer struct {
	next      uint
	retracted []uint
}

func (f *fakeAnnouncer) Announce(*models.MaintenanceWindow) (uint, error) {
	f.next++
	return f.next, nil
}
func (f *fakeAnnouncer) Retract(id uint) error { f.retracted = append(f.retracted, id); return nil }

type fixture struct {
	svc   *Service
	now   time.Time
	q     *fakeQueues
	ann   *fakeAnnouncer
	syncs chan uint
}

func newFixture(t *testing.T, pinned models.MaintenanceLevel) *fixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.MaintenanceWindow{}); err != nil {
		t.Fatal(err)
	}
	f := &fixture{now: time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC), q: &fakeQueues{paused: map[string]bool{}}, ann: &fakeAnnouncer{}, syncs: make(chan uint, 4)}
	f.svc = NewService(repositories.NewMaintenanceRepository(db), pinned)
	f.svc.now = func() time.Time { return f.now }
	f.svc.SetQueues(f.q)
	f.svc.SetAnnouncer(f.ann)
	f.svc.SetSyncReplayer(func(_ context.Context, id uint) { f.syncs <- id })
	return f
}

func (f *fixture) advance(d time.Duration) {
	f.now = f.now.Add(d)
	f.svc.invalidate()
}

func at(t time.Time) *time.Time { return &t }

func TestStartNowGatesAndPausesWork(t *testing.T) {
	f := newFixture(t, "")
	w, err := f.svc.Start(context.Background(), Input{Level: models.MaintenanceFull, PauseWork: true}, Actor{ID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if w.Status != models.MaintenanceActive {
		t.Fatalf("status = %s, want active", w.Status)
	}
	if a := f.svc.Active(); a == nil || a.ID != w.ID {
		t.Fatalf("active = %+v", a)
	}
	for _, q := range PausedQueues {
		if !f.q.paused[q] {
			t.Errorf("queue %s not paused", q)
		}
	}
	if f.q.paused["low"] || f.q.paused["control"] {
		t.Error("low and control must keep running")
	}
	if _, err := f.svc.End(context.Background(), w.ID, Actor{ID: 1}); err != nil {
		t.Fatal(err)
	}
	if f.svc.Active() != nil {
		t.Fatal("window still active after End")
	}
	if f.q.paused["deploy"] {
		t.Error("deploy queue still paused after End")
	}
}

func TestScheduledWindowStartsAndEndsOnTick(t *testing.T) {
	f := newFixture(t, "")
	ctx := context.Background()
	w, err := f.svc.Start(ctx, Input{
		Level: models.MaintenanceReadOnly, StartsAt: at(f.now.Add(time.Hour)), EndsAt: at(f.now.Add(2 * time.Hour)),
		NoticeMinutes: 30, PauseWork: true,
	}, Actor{ID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if w.Status != models.MaintenanceUpcoming || f.svc.Active() != nil {
		t.Fatal("a scheduled window must not gate before it starts")
	}
	if f.svc.Notice() != nil {
		t.Fatal("notice shown before its lead time")
	}
	f.advance(31 * time.Minute)
	if err := f.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if n := f.svc.Notice(); n == nil || n.ID != w.ID {
		t.Fatal("notice not shown inside its lead time")
	}
	if f.ann.next != 1 {
		t.Fatalf("announcements published = %d, want 1", f.ann.next)
	}
	if err := f.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if f.ann.next != 1 {
		t.Fatal("advance notice published twice")
	}
	f.advance(30 * time.Minute)
	if err := f.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if a := f.svc.Active(); a == nil || a.Level != models.MaintenanceReadOnly {
		t.Fatal("scheduled window did not start")
	}
	if !f.q.paused["deploy"] {
		t.Error("work not paused at the scheduled start")
	}
	if !slices.Equal(f.ann.retracted, []uint{1}) {
		t.Errorf("advance notice not retracted at start: retracted = %v", f.ann.retracted)
	}
	f.advance(time.Hour)
	if err := f.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if f.svc.Active() != nil {
		t.Fatal("window did not end at its end time")
	}
	if f.q.paused["deploy"] {
		t.Error("work still paused after the window ended")
	}
	if !slices.Equal(f.ann.retracted, []uint{1}) {
		t.Errorf("retracted = %v, want [1]", f.ann.retracted)
	}
}

func TestOverlappingWindowsAreRefused(t *testing.T) {
	f := newFixture(t, "")
	ctx := context.Background()
	if _, err := f.svc.Start(ctx, Input{Level: models.MaintenanceFull, StartsAt: at(f.now.Add(time.Hour)), EndsAt: at(f.now.Add(3 * time.Hour))}, Actor{}); err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.Start(ctx, Input{Level: models.MaintenanceFull, StartsAt: at(f.now.Add(2 * time.Hour))}, Actor{})
	if !errors.Is(err, ErrOverlap) {
		t.Fatalf("err = %v, want ErrOverlap", err)
	}
	if _, err := f.svc.Start(ctx, Input{Level: models.MaintenanceFull, EndsAt: at(f.now.Add(time.Hour))}, Actor{}); err != nil {
		t.Fatalf("a window ending as the next starts must be allowed: %v", err)
	}
}

func TestHeldSyncsReplayWhenTheWindowEnds(t *testing.T) {
	f := newFixture(t, "")
	ctx := context.Background()
	w, err := f.svc.Start(ctx, Input{Level: models.MaintenanceFull, PauseWork: true}, Actor{})
	if err != nil {
		t.Fatal(err)
	}
	if !f.svc.HoldSync(7) {
		t.Fatal("sync not held while work is paused")
	}
	if !f.svc.HoldSync(7) {
		t.Fatal("a repeated hold of the same source must still report held")
	}
	if _, err := f.svc.End(ctx, w.ID, Actor{}); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-f.syncs:
		if id != 7 {
			t.Fatalf("replayed %d, want 7", id)
		}
	case <-time.After(time.Second):
		t.Fatal("held sync not replayed")
	}
	select {
	case id := <-f.syncs:
		t.Fatalf("source %d replayed twice", id)
	case <-time.After(50 * time.Millisecond):
	}
	if f.svc.HoldSync(8) {
		t.Fatal("sync held with no active window")
	}
}

func TestPinnedLevelLocksTheWindows(t *testing.T) {
	f := newFixture(t, models.MaintenanceReadOnly)
	a := f.svc.Active()
	if a == nil || a.Level != models.MaintenanceReadOnly || a.Source != models.MaintenanceSourceEnv {
		t.Fatalf("active = %+v, want the env-pinned window", a)
	}
	if _, err := f.svc.Start(context.Background(), Input{Level: models.MaintenanceFull}, Actor{}); !errors.Is(err, ErrPinned) {
		t.Fatalf("err = %v, want ErrPinned", err)
	}
	if _, err := f.svc.EndActive(context.Background(), Actor{}); !errors.Is(err, ErrPinned) {
		t.Fatalf("err = %v, want ErrPinned", err)
	}
}

func TestInputValidation(t *testing.T) {
	f := newFixture(t, "")
	ctx := context.Background()
	cases := []Input{
		{Level: "half"},
		{Level: models.MaintenanceFull, EndsAt: at(f.now.Add(-time.Minute))},
		{Level: models.MaintenanceFull, AllowIPs: []string{"not-an-ip"}},
		{Level: models.MaintenanceFull, NoticeMinutes: -1},
	}
	for i, in := range cases {
		if _, err := f.svc.Start(ctx, in, Actor{}); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	w, err := f.svc.Start(ctx, Input{Level: models.MaintenanceFull, AllowIPs: []string{" 10.0.0.0/8 ", "", "192.0.2.4"}}, Actor{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(w.AllowIPs, []string{"10.0.0.0/8", "192.0.2.4"}) {
		t.Fatalf("allow IPs = %v", w.AllowIPs)
	}
}

func TestHeldSyncsLeftByAnotherProcessReplayOnTick(t *testing.T) {
	f := newFixture(t, "")
	ctx := context.Background()
	w, err := f.svc.Start(ctx, Input{Level: models.MaintenanceFull, PauseWork: true}, Actor{})
	if err != nil {
		t.Fatal(err)
	}
	f.svc.HoldSync(9)
	replay := f.svc.replay
	f.svc.replay = nil
	if _, err := f.svc.End(ctx, w.ID, Actor{}); err != nil {
		t.Fatal(err)
	}
	f.svc.replay = replay
	if err := f.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-f.syncs:
		if id != 9 {
			t.Fatalf("replayed %d, want 9", id)
		}
	case <-time.After(time.Second):
		t.Fatal("held sync not replayed by the tick")
	}
	if err := f.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-f.syncs:
		t.Fatalf("source %d replayed twice", id)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestSchedulingGateOnlyGuardsLaterStarts(t *testing.T) {
	f := newFixture(t, "")
	ctx := context.Background()
	unlicensed := errors.New("unlicensed")
	licensed := true
	f.svc.SetSchedulingGate(func() error {
		if licensed {
			return nil
		}
		return unlicensed
	})
	later := Input{Level: models.MaintenanceReadOnly, StartsAt: at(f.now.Add(time.Hour)), EndsAt: at(f.now.Add(2 * time.Hour))}
	scheduled, err := f.svc.Start(ctx, later, Actor{ID: 1})
	if err != nil {
		t.Fatal(err)
	}

	licensed = false
	if _, err := f.svc.Start(ctx, Input{Level: models.MaintenanceFull, StartsAt: at(f.now.Add(3 * time.Hour))}, Actor{ID: 1}); !errors.Is(err, unlicensed) {
		t.Fatalf("start later: err = %v, want the gate's error", err)
	}
	if _, err := f.svc.Update(ctx, scheduled.ID, later, Actor{ID: 1}); !errors.Is(err, unlicensed) {
		t.Fatalf("reschedule: err = %v, want the gate's error", err)
	}

	f.advance(61 * time.Minute)
	if err := f.svc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if a := f.svc.Active(); a == nil || a.ID != scheduled.ID {
		t.Fatal("a window scheduled while licensed must still start after the license lapses")
	}
	if _, err := f.svc.Update(ctx, scheduled.ID, Input{Level: models.MaintenanceFull, EndsAt: at(f.now.Add(time.Hour))}, Actor{ID: 1}); err != nil {
		t.Fatalf("editing an active window: %v", err)
	}
	if _, err := f.svc.End(ctx, scheduled.ID, Actor{ID: 1}); err != nil {
		t.Fatalf("end: %v", err)
	}
	if _, err := f.svc.Start(ctx, Input{Level: models.MaintenanceFull}, Actor{ID: 1}); err != nil {
		t.Fatalf("start now without the license: %v", err)
	}
}
