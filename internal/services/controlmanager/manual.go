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

package controlmanager

import (
	"context"
	"errors"

	"github.com/miabi-io/miabi/internal/drift"
)

// ErrNoSweep means this control plane holds no findings: it is standing by, or has not swept yet.
var ErrNoSweep = errors.New("no reconciliation check has run on this control plane yet")

type Actor struct {
	UserID uint
	Name   string
}

const (
	OutcomeStarted = "started"
	OutcomeRefused = "refused"
	OutcomeFailed  = "failed"
)

type ManualResult struct {
	Key          string `json:"key"`
	Name         string `json:"name"`
	Action       string `json:"action,omitempty"` // redeploy | start | gateway_ensure
	Outcome      string `json:"outcome"`          // started | refused | failed
	Reason       string `json:"reason,omitempty"`
	DeploymentID uint   `json:"deployment_id,omitempty"`
}

func (a actionable) actorLabel() string {
	if a.by != nil {
		return a.by.Name
	}
	return actorName
}

func (a actionable) actorID() *uint {
	if a.by == nil || a.by.UserID == 0 {
		return nil
	}
	id := a.by.UserID
	return &id
}

// Restore acts on confirmed findings now, whatever the mode, the app's policy or the backoff; no keys means every one with a recommended action.
func (s *Service) Restore(ctx context.Context, keys []string, by Actor) ([]ManualResult, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()

	s.mu.Lock()
	swept := s.lastSweep != nil
	findings := make(map[string]Finding, len(s.findings))
	for k, f := range s.findings {
		findings[k] = *f
	}
	s.mu.Unlock()
	if !swept {
		return nil, ErrNoSweep
	}

	if len(keys) == 0 {
		for k, f := range findings {
			// A container stopped outside Miabi may have been stopped on purpose, so only a row action starts it.
			if f.Confirmed && manualKind(f) && f.Action != drift.ActionNone {
				keys = append(keys, k)
			}
		}
	}
	byKey, busy, err := s.planIndex(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]ManualResult, 0, len(keys))
	for _, key := range keys {
		f, ok := findings[key]
		res := ManualResult{Key: key, Name: f.Name}
		it := byKey[key]
		if reason := s.refuseManual(f, ok, it, busy); reason != "" {
			res.Outcome, res.Reason = OutcomeRefused, reason
			out = append(out, res)
			continue
		}
		d := actionable{it: it, f: f, by: &by}
		res.Action = d.action()
		// A person looked at it, so the breaker and backoff the automatic path keeps no longer apply.
		s.mu.Lock()
		a := s.attemptLocked(key)
		a.breakerOpen, a.failures = false, 0
		s.mu.Unlock()
		dep, err := s.restore(ctx, d)
		if err != nil {
			s.failed(d, err)
			res.Outcome, res.Reason = OutcomeFailed, err.Error()
			out = append(out, res)
			continue
		}
		s.started(d, dep)
		res.Outcome = OutcomeStarted
		if dep != nil {
			res.DeploymentID = dep.ID
		}
		out = append(out, res)
	}
	return out, nil
}

func (s *Service) planIndex(ctx context.Context) (map[string]*item, map[uint]bool, error) {
	items, err := s.plan(ctx)
	if err != nil {
		return nil, nil, err
	}
	byKey := make(map[string]*item, len(items))
	for i := range items {
		byKey[items[i].key] = &items[i]
	}
	busy := map[uint]bool{}
	if ids, err := s.deploys.InProgressAppIDs(); err == nil {
		for _, id := range ids {
			busy[id] = true
		}
	}
	return byKey, busy, nil
}

// Lost data and someone else's gateway stay with a person, whoever asks.
func manualKind(f Finding) bool {
	switch f.Kind {
	case kindContainer, kindService:
		return true
	case kindGateway:
		return f.Action != drift.ActionNone
	}
	return false
}

func (s *Service) refuseManual(f Finding, found bool, it *item, busy map[uint]bool) string {
	switch {
	case !found:
		return "it is no longer reported as missing"
	case !f.Confirmed:
		return "it has been seen missing only once; the next check confirms it"
	case f.Kind == kindVolume:
		return "lost data comes back from a backup you choose, never from a redeploy"
	case !manualKind(f):
		return "the gateway was imported, so Miabi does not manage its container"
	// Before the plan lookup: the plan leaves out apps with a deploy under way.
	case f.OwnerKind == drift.OwnerApp && busy[f.OwnerID]:
		return "a deployment of it is already queued or running"
	case it == nil:
		return "it is no longer expected to run"
	}
	if it.app != nil && it.app.Status.Transitional() {
		return "a Miabi operation is already running on it (" + string(it.app.Status) + ")"
	}
	// Starting the same container again needs no redeployer, and a database has no app.
	if f.Class != drift.ClassStartFailed && (it.kind == kindContainer || it.kind == kindService) && (it.app == nil || s.redeployer == nil) {
		return "redeploying is not available on this control plane"
	}
	if it.kind == kindGateway && s.gateways == nil {
		return "gateway repair is not available on this control plane"
	}
	return s.refuse(it)
}
