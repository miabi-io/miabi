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
	"strings"
	"time"

	"github.com/miabi-io/miabi/internal/drift"
)

var ErrFindingGone = errors.New("this workload is no longer reported as missing")

const inspectTimeout = 5 * time.Second

type FindingDetail struct {
	Finding
	// StoppedAt is when the engine saw the container exit; a removed one has nothing left to ask.
	StoppedAt  string `json:"stopped_at,omitempty"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	Restorable bool   `json:"restorable"`
	// RefusedReason is the same refusal Restore would give, so the button never promises what the server refuses.
	RefusedReason string `json:"refused_reason,omitempty"`
}

func (s *Service) Detail(ctx context.Context, key string) (FindingDetail, error) {
	s.mu.Lock()
	swept := s.lastSweep != nil
	f, ok := s.findings[key]
	var d FindingDetail
	if ok {
		d.Finding = s.reportLocked(key, f)
	}
	s.mu.Unlock()
	switch {
	case !swept:
		return d, ErrNoSweep
	case !ok:
		return d, ErrFindingGone
	}

	byKey, busy, err := s.planIndex(ctx)
	if err != nil {
		d.RefusedReason = "the platform's expected state could not be read: " + err.Error()
		return d, nil
	}
	it := byKey[key]
	d.RefusedReason = s.refuseManual(d.Finding, true, it, busy)
	d.Restorable = d.RefusedReason == ""
	if it != nil && d.Kind == kindContainer && (d.Class == drift.ClassStopped || d.Class == drift.ClassStartFailed) && it.containerID != "" {
		s.stoppedAt(ctx, &d, it)
	}
	return d, nil
}

// Best effort: an unreachable node leaves the stop time unknown, never fails the page.
func (s *Service) stoppedAt(ctx context.Context, d *FindingDetail, it *item) {
	dc, err := s.nodes.For(it.nodeID)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, inspectTimeout)
	defer cancel()
	c, err := dc.InspectContainer(ctx, it.containerID)
	if err != nil || c.State == "running" {
		return
	}
	// The engine's zero time means it never finished.
	if c.FinishedAt != "" && !strings.HasPrefix(c.FinishedAt, "0001-") {
		d.StoppedAt = c.FinishedAt
	}
	code := c.ExitCode
	d.ExitCode = &code
}
