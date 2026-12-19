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

// Package maintenance owns platform maintenance windows: whether the platform is gated, and the work held while it is.
package maintenance

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/metrics"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/gorm"
)

const (
	MaxMessage     = 500
	MaxReason      = 1000
	DefaultMessage = "The platform is under maintenance."
)

// PausedQueues are the asynq queues that deploy or change workloads; low and control keep running so notifications and exports finish.
var PausedQueues = []string{"deploy", "default", "node"}

// A replica that did not make the change catches up within this, which is also the most a user waits for the gate to lift.
const cacheTTL = 2 * time.Second

var (
	ErrPinned   = &Error{code: "MAINTENANCE_PINNED", msg: "maintenance is pinned by MIABI_MAINTENANCE_MODE; change the environment to lift it"}
	ErrOverlap  = &Error{code: "MAINTENANCE_OVERLAP", msg: "another maintenance window already covers that time"}
	ErrNotFound = &Error{code: "NOT_FOUND", msg: "maintenance window not found"}
	ErrEnded    = &Error{code: "MAINTENANCE_ENDED", msg: "this maintenance window has already ended"}
)

type Error struct{ code, msg string }

func (e *Error) Error() string   { return e.msg }
func (e *Error) Code() string    { return e.code }
func (e *Error) Message() string { return e.msg }

func invalid(format string, a ...any) error {
	return &Error{code: "INVALID_MAINTENANCE", msg: fmt.Sprintf(format, a...)}
}

type Queues interface {
	PauseQueue(name string) error
	UnpauseQueue(name string) error
}

type Notifier interface {
	NotifyAdmins(item models.Notification) error
}

type Announcer interface {
	Announce(w *models.MaintenanceWindow) (uint, error)
	Retract(id uint) error
}

type Recorder interface {
	Record(e audit.Entry)
}

type Actor struct {
	ID   uint
	Name string
	IP   string
}

type Input struct {
	Level         models.MaintenanceLevel
	Message       string
	Reason        string
	StartsAt      *time.Time
	EndsAt        *time.Time
	PauseWork     bool
	NoticeMinutes int
	AllowIPs      []string
	Source        models.MaintenanceSource
}

type State struct {
	Active   *models.MaintenanceWindow  `json:"active"`
	Upcoming []models.MaintenanceWindow `json:"upcoming"`
	// Pinned is set while MIABI_MAINTENANCE_MODE holds the platform; the console cannot change it then.
	Pinned bool `json:"pinned"`
}

type Service struct {
	repo   *repositories.MaintenanceRepository
	pinned models.MaintenanceLevel
	bootAt time.Time
	now    func() time.Time

	queues    Queues
	notifier  Notifier
	announcer Announcer
	audit     Recorder
	replay    func(ctx context.Context, sourceID uint)
	schedule  func() error

	mu       sync.Mutex
	cache    *State
	cachedAt time.Time
}

func NewService(repo *repositories.MaintenanceRepository, pinned models.MaintenanceLevel) *Service {
	if !pinned.Valid() {
		pinned = ""
	}
	return &Service{repo: repo, pinned: pinned, bootAt: time.Now().UTC(), now: time.Now}
}

func (s *Service) SetQueues(q Queues)                                    { s.queues = q }
func (s *Service) SetNotifier(n Notifier)                                { s.notifier = n }
func (s *Service) SetAnnouncer(a Announcer)                              { s.announcer = a }
func (s *Service) SetAudit(r Recorder)                                   { s.audit = r }
func (s *Service) SetSyncReplayer(fn func(ctx context.Context, id uint)) { s.replay = fn }

// SetSchedulingGate guards windows that start later; windows already scheduled still run without it.
func (s *Service) SetSchedulingGate(gate func() error) { s.schedule = gate }

func (s *Service) mayStartLater(w *models.MaintenanceWindow, now time.Time) error {
	if s.schedule == nil || !w.StartsAt.After(now) {
		return nil
	}
	if err := s.schedule(); err != nil {
		return fmt.Errorf("scheduling maintenance for later: %w", err)
	}
	return nil
}

func (s *Service) Pinned() bool { return s.pinned != "" }

// Current never fails: a database error leaves the platform open rather than locking everyone out.
func (s *Service) Current() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if s.cache != nil && now.Sub(s.cachedAt) < cacheTTL {
		return *s.cache
	}
	st, err := s.load(now)
	if err != nil {
		logger.Error("maintenance: failed to load windows", "error", err)
		if s.cache != nil {
			return *s.cache
		}
		st = State{Pinned: s.Pinned()}
		if s.Pinned() {
			st.Active = s.pinnedWindow()
		}
	}
	s.cache, s.cachedAt = &st, now
	level := ""
	if st.Active != nil {
		level = string(st.Active.Level)
	}
	metrics.SetMaintenance(level, st.Active != nil && st.Active.PauseWork)
	return st
}

func (s *Service) Active() *models.MaintenanceWindow { return s.Current().Active }

func (s *Service) WorkPaused() bool {
	a := s.Active()
	return a != nil && a.PauseWork
}

// Notice is the active window, else the next one once its advance notice has begun.
func (s *Service) Notice() *models.MaintenanceWindow {
	st := s.Current()
	if st.Active != nil {
		return st.Active
	}
	now := s.now().UTC()
	for i := range st.Upcoming {
		w := st.Upcoming[i]
		if from := w.NoticeFrom(); !from.IsZero() && !now.Before(from) {
			return &w
		}
	}
	return nil
}

func (s *Service) invalidate() {
	s.mu.Lock()
	s.cache = nil
	s.mu.Unlock()
}

func (s *Service) load(now time.Time) (State, error) {
	st := State{Pinned: s.Pinned(), Upcoming: []models.MaintenanceWindow{}}
	open, err := s.repo.Open()
	if err != nil {
		return st, err
	}
	for i := range open {
		w := open[i]
		w.Status = w.State(now)
		switch w.Status {
		case models.MaintenanceActive:
			if st.Active == nil {
				st.Active = &w
			}
		case models.MaintenanceUpcoming:
			st.Upcoming = append(st.Upcoming, w)
		}
	}
	if s.Pinned() {
		st.Active = s.pinnedWindow()
	}
	return st, nil
}

func (s *Service) pinnedWindow() *models.MaintenanceWindow {
	return &models.MaintenanceWindow{
		Level: s.pinned, Source: models.MaintenanceSourceEnv, StartsAt: s.bootAt,
		Status: models.MaintenanceActive, Started: true,
	}
}

func (s *Service) Get(id uint) (*models.MaintenanceWindow, error) {
	w, err := s.repo.FindByID(id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	w.Status = w.State(s.now().UTC())
	return w, nil
}

func (s *Service) History(offset, limit int) ([]models.MaintenanceWindow, int64, error) {
	rows, total, err := s.repo.History(offset, limit)
	for i := range rows {
		rows[i].Status = models.MaintenanceEnded
	}
	return rows, total, err
}

// Start opens a window now, or schedules it when StartsAt lies ahead.
func (s *Service) Start(ctx context.Context, in Input, actor Actor) (*models.MaintenanceWindow, error) {
	if s.Pinned() {
		return nil, ErrPinned
	}
	now := s.now().UTC()
	w := &models.MaintenanceWindow{
		Source:        orSource(in.Source),
		CreatedBy:     actor.ID,
		CreatedByName: actor.Name,
	}
	if err := s.apply(w, in, now, true); err != nil {
		return nil, err
	}
	if err := s.mayStartLater(w, now); err != nil {
		return nil, err
	}
	if err := s.checkOverlap(w, now); err != nil {
		return nil, err
	}
	if err := s.repo.Create(w); err != nil {
		return nil, err
	}
	s.invalidate()
	w.Status = w.State(now)
	if w.Status == models.MaintenanceActive {
		s.started(ctx, w, &actor)
	}
	s.record(&actor, "platform.maintenance."+map[bool]string{true: "started", false: "scheduled"}[w.Status == models.MaintenanceActive], w)
	return w, nil
}

// Update edits an open window; an active window keeps its start time.
func (s *Service) Update(ctx context.Context, id uint, in Input, actor Actor) (*models.MaintenanceWindow, error) {
	if s.Pinned() {
		return nil, ErrPinned
	}
	w, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if w.Status == models.MaintenanceEnded {
		return nil, ErrEnded
	}
	now := s.now().UTC()
	active := w.Status == models.MaintenanceActive
	wasPaused := w.PauseWork
	if err := s.apply(w, in, now, !active); err != nil {
		return nil, err
	}
	if err := s.mayStartLater(w, now); err != nil {
		return nil, err
	}
	if err := s.checkOverlap(w, now); err != nil {
		return nil, err
	}
	// The notice already sent may name the old time; the next tick publishes a fresh one.
	if !active && w.AnnouncementID != nil {
		s.retract(w)
	}
	if err := s.repo.Save(w); err != nil {
		return nil, err
	}
	s.invalidate()
	if active && wasPaused != w.PauseWork {
		s.setQueuesPaused(w.PauseWork)
		if !w.PauseWork {
			s.replayHeld(ctx, w)
		}
	}
	w.Status = w.State(now)
	s.record(&actor, "platform.maintenance.updated", w)
	return w, nil
}

// End closes an active window, or cancels one that has not started.
func (s *Service) End(ctx context.Context, id uint, actor Actor) (*models.MaintenanceWindow, error) {
	if s.Pinned() {
		return nil, ErrPinned
	}
	w, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if w.Status == models.MaintenanceEnded {
		return nil, ErrEnded
	}
	now := s.now().UTC()
	upcoming := w.Status == models.MaintenanceUpcoming
	w.EndedAt = &now
	w.EndedBy = &actor.ID
	w.EndedByName = actor.Name
	w.Cancelled = upcoming
	if err := s.repo.Save(w); err != nil {
		return nil, err
	}
	s.invalidate()
	w.Status = models.MaintenanceEnded
	if upcoming {
		s.retract(w)
		s.record(&actor, "platform.maintenance.cancelled", w)
		return w, nil
	}
	s.ended(ctx, w, &actor)
	s.record(&actor, "platform.maintenance.ended", w)
	return w, nil
}

func (s *Service) EndActive(ctx context.Context, actor Actor) (*models.MaintenanceWindow, error) {
	s.invalidate()
	a := s.Active()
	if a == nil {
		return nil, nil
	}
	if a.ID == 0 {
		return nil, ErrPinned
	}
	return s.End(ctx, a.ID, actor)
}

// HoldSync records a GitOps push that arrived while work is paused; it syncs when the window ends.
func (s *Service) HoldSync(sourceID uint) bool {
	s.invalidate()
	a := s.Active()
	if a == nil || !a.PauseWork || a.ID == 0 {
		return false
	}
	w, err := s.repo.FindByID(a.ID)
	if err != nil {
		logger.Error("maintenance: failed to hold a GitOps sync", "source", sourceID, "error", err)
		return false
	}
	if !slices.Contains(w.HeldSyncs, sourceID) {
		w.HeldSyncs = append(w.HeldSyncs, sourceID)
		if err := s.repo.Save(w); err != nil {
			logger.Error("maintenance: failed to hold a GitOps sync", "source", sourceID, "error", err)
			return false
		}
	}
	s.invalidate()
	return true
}

// Tick runs on the leader: it ends windows past their end, fires scheduled starts, publishes notices and keeps the queues in step.
func (s *Service) Tick(ctx context.Context) error {
	now := s.now().UTC()
	due, err := s.repo.EndDue(now)
	if err != nil {
		return err
	}
	if len(due) > 0 {
		s.invalidate()
	}
	for i := range due {
		w := due[i]
		if w.Started || !w.StartsAt.After(now) {
			s.ended(ctx, &w, nil)
			s.record(nil, "platform.maintenance.ended", &w)
		}
	}
	if s.replay != nil {
		leftover, err := s.repo.EndedWithHeldSyncs()
		if err != nil {
			return err
		}
		for i := range leftover {
			s.replayHeld(ctx, &leftover[i])
		}
	}
	st := s.Current()
	if a := st.Active; a != nil && a.ID != 0 && !a.Started {
		s.started(ctx, a, nil)
		s.record(nil, "platform.maintenance.started", a)
	}
	s.setQueuesPaused(st.Active != nil && st.Active.PauseWork)
	for i := range st.Upcoming {
		w := st.Upcoming[i]
		if w.AnnouncementID != nil || s.announcer == nil {
			continue
		}
		if from := w.NoticeFrom(); from.IsZero() || now.Before(from) {
			continue
		}
		id, err := s.announcer.Announce(&w)
		if err != nil {
			logger.Warn("maintenance: advance notice not published", "window", w.ID, "error", err)
			continue
		}
		if id == 0 {
			continue
		}
		w.AnnouncementID = &id
		if err := s.repo.Save(&w); err != nil {
			return err
		}
		s.invalidate()
	}
	return nil
}

func (s *Service) started(_ context.Context, w *models.MaintenanceWindow, actor *Actor) {
	if w.ID != 0 && !w.Started {
		w.Started = true
		if err := s.repo.Save(w); err != nil {
			logger.Error("maintenance: failed to mark the window started", "window", w.ID, "error", err)
		}
		s.invalidate()
	}
	// The active-window banner takes over from the advance notice.
	s.retract(w)
	if w.PauseWork {
		s.setQueuesPaused(true)
	}
	logger.Info("platform maintenance started", "window", w.ID, "level", w.Level, "pause_work", w.PauseWork)
	s.notify(models.AlertWarning, "Platform maintenance started",
		fmt.Sprintf("%s maintenance is active%s.", levelLabel(w.Level), byWhom(actor)))
}

func (s *Service) ended(ctx context.Context, w *models.MaintenanceWindow, actor *Actor) {
	s.setQueuesPaused(false)
	s.replayHeld(ctx, w)
	s.retract(w)
	logger.Info("platform maintenance ended", "window", w.ID)
	s.notify(models.AlertInfo, "Platform maintenance ended", "The platform is open again"+byWhom(actor)+".")
}

func (s *Service) replayHeld(ctx context.Context, w *models.MaintenanceWindow) {
	// Without a replayer (the CLI process) the syncs stay on the row for the leader's next tick.
	if len(w.HeldSyncs) == 0 || s.replay == nil {
		return
	}
	held := w.HeldSyncs
	w.HeldSyncs = nil
	if err := s.repo.Save(w); err != nil {
		logger.Error("maintenance: failed to clear held GitOps syncs", "window", w.ID, "error", err)
	}
	for _, id := range held {
		go s.replay(context.WithoutCancel(ctx), id)
	}
}

func (s *Service) retract(w *models.MaintenanceWindow) {
	if w.AnnouncementID == nil || s.announcer == nil {
		return
	}
	if err := s.announcer.Retract(*w.AnnouncementID); err != nil {
		logger.Warn("maintenance: advance notice not retracted", "window", w.ID, "error", err)
		return
	}
	w.AnnouncementID = nil
	if err := s.repo.Save(w); err != nil {
		logger.Error("maintenance: failed to save the window", "window", w.ID, "error", err)
	}
}

// asynq refuses to pause a paused queue and to resume a running one; both are the state we want.
func (s *Service) setQueuesPaused(paused bool) {
	if s.queues == nil {
		return
	}
	for _, q := range PausedQueues {
		var err error
		if paused {
			err = s.queues.PauseQueue(q)
		} else {
			err = s.queues.UnpauseQueue(q)
		}
		if err != nil && !strings.Contains(err.Error(), "already paused") && !strings.Contains(err.Error(), "not paused") {
			logger.Warn("maintenance: queue state not changed", "queue", q, "paused", paused, "error", err)
		}
	}
}

func (s *Service) notify(sev models.AlertSeverity, title, body string) {
	if s.notifier == nil {
		return
	}
	if err := s.notifier.NotifyAdmins(models.Notification{
		Kind: models.NotificationKindInfo, Severity: sev, Title: title, Body: body,
		SubjectLink: "/admin/maintenance",
	}); err != nil {
		logger.Warn("maintenance: admins not notified", "error", err)
	}
}

func (s *Service) record(actor *Actor, action string, w *models.MaintenanceWindow) {
	if s.audit == nil {
		return
	}
	e := audit.Entry{
		Action: action, TargetType: "maintenance", TargetID: fmt.Sprint(w.ID),
		Metadata: map[string]any{
			"level": string(w.Level), "source": string(w.Source), "pause_work": w.PauseWork,
			"starts_at": w.StartsAt, "ends_at": w.EndsAt,
		},
	}
	if actor != nil {
		id := actor.ID
		if id != 0 {
			e.ActorID = &id
		}
		e.IP = actor.IP
	}
	s.audit.Record(e)
}

func (s *Service) apply(w *models.MaintenanceWindow, in Input, now time.Time, setStart bool) error {
	if !in.Level.Valid() {
		return invalid("level must be read_only or full")
	}
	msg := strings.TrimSpace(in.Message)
	if len([]rune(msg)) > MaxMessage {
		return invalid("the message is limited to %d characters", MaxMessage)
	}
	reason := strings.TrimSpace(in.Reason)
	if len([]rune(reason)) > MaxReason {
		return invalid("the reason is limited to %d characters", MaxReason)
	}
	if in.NoticeMinutes < 0 || in.NoticeMinutes > 7*24*60 {
		return invalid("the advance notice must be between 0 and 7 days")
	}
	ips := make([]string, 0, len(in.AllowIPs))
	for _, raw := range in.AllowIPs {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if net.ParseIP(v) == nil {
			if _, _, err := net.ParseCIDR(v); err != nil {
				return invalid("%q is neither an IP address nor a CIDR range", v)
			}
		}
		ips = append(ips, v)
	}
	if setStart {
		start := now
		if in.StartsAt != nil && in.StartsAt.After(now) {
			start = in.StartsAt.UTC()
		}
		w.StartsAt = start
	}
	var end *time.Time
	if in.EndsAt != nil {
		e := in.EndsAt.UTC()
		if !e.After(w.StartsAt) || !e.After(now) {
			return invalid("the end must be after the start and in the future")
		}
		end = &e
	}
	w.Level = in.Level
	w.Message = msg
	w.Reason = reason
	w.EndsAt = end
	w.PauseWork = in.PauseWork
	w.NoticeMinutes = in.NoticeMinutes
	w.AllowIPs = ips
	return nil
}

// One window at a time keeps "is the platform in maintenance" a single answer.
func (s *Service) checkOverlap(w *models.MaintenanceWindow, now time.Time) error {
	open, err := s.repo.Open()
	if err != nil {
		return err
	}
	for i := range open {
		o := open[i]
		if o.ID == w.ID || o.State(now) == models.MaintenanceEnded {
			continue
		}
		if overlaps(w.StartsAt, w.EndsAt, o.StartsAt, o.EndsAt) {
			return ErrOverlap
		}
	}
	return nil
}

func overlaps(aStart time.Time, aEnd *time.Time, bStart time.Time, bEnd *time.Time) bool {
	aBeforeB := aEnd != nil && !aEnd.After(bStart)
	bBeforeA := bEnd != nil && !bEnd.After(aStart)
	return !aBeforeB && !bBeforeA
}

func orSource(s models.MaintenanceSource) models.MaintenanceSource {
	if s == "" {
		return models.MaintenanceSourceConsole
	}
	return s
}

func levelLabel(l models.MaintenanceLevel) string {
	if l == models.MaintenanceReadOnly {
		return "Read-only"
	}
	return "Full"
}

func byWhom(a *Actor) string {
	if a == nil {
		return " (scheduled)"
	}
	if a.Name != "" {
		return ", by " + a.Name
	}
	return ""
}
