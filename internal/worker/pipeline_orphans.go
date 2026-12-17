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

package worker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/runners"
)

// OrphanAdopter is the part of the dispatcher that recovers runs a previous control-plane process left running.
type OrphanAdopter interface {
	ClassifyOrphan(run *models.PipelineRun, now time.Time) runners.OrphanAction
	Adopt(ctx context.Context, runID uint, load func() (runners.JobInputs, bool, error)) error
	Abandon(run *models.PipelineRun)
}

// SweepOrphans adopts or fails runs no dispatch owns; it is safe on every replica, as adoption needs the runner's tunnel here.
func (h *PipelineHandler) SweepOrphans(ctx context.Context) {
	adopter, ok := h.dispatcher.(OrphanAdopter)
	if !ok {
		return
	}
	runs, err := h.pipelines.ListRunningOnRunners()
	if err != nil {
		logger.Warn("list running pipeline runs failed", "error", err)
		return
	}
	now := time.Now()
	for i := range runs {
		run := &runs[i]
		switch adopter.ClassifyOrphan(run, now) {
		case runners.OrphanAdopt:
			go h.adopt(ctx, adopter, run.ID)
		case runners.OrphanFail:
			h.failOrphan(adopter, run.ID, fmt.Errorf("the control plane restarted during this run and runner %d did not reconnect", *run.RunnerID))
		}
	}
}

func (h *PipelineHandler) adopt(ctx context.Context, adopter OrphanAdopter, runID uint) {
	var run *models.PipelineRun
	var in runners.JobInputs
	err := adopter.Adopt(ctx, runID, func() (runners.JobInputs, bool, error) {
		r, err := h.pipelines.FindRunByID(runID)
		if err != nil {
			return runners.JobInputs{}, false, err
		}
		if r.Status != models.PipelineRunRunning {
			return runners.JobInputs{}, false, nil
		}
		run = r
		def, err := h.pipelines.FindInWorkspace(r.WorkspaceID, r.PipelineID)
		if err != nil {
			return runners.JobInputs{}, false, runners.ErrNotAdoptable{Reason: "its pipeline no longer exists"}
		}
		in, err = h.jobInputs(r, def)
		if err != nil {
			return runners.JobInputs{}, false, runners.ErrNotAdoptable{Reason: err.Error()}
		}
		return in, true, nil
	})
	switch {
	case run == nil, errors.Is(err, runners.ErrRunClaimed), errors.Is(err, runners.ErrRunnerOffline), errors.Is(err, runners.ErrHandedOff):
		return
	case err == nil:
		h.markCacheBuilt(run, in)
	case ctx.Err() != nil:
		return
	default:
		if run.Status.IsTerminal() {
			return
		}
		_ = h.failRun(run, err)
	}
}

func (h *PipelineHandler) failOrphan(adopter OrphanAdopter, runID uint, cause error) {
	run, err := h.pipelines.FindRunByID(runID)
	if err != nil || run.Status != models.PipelineRunRunning {
		return
	}
	adopter.Abandon(run)
	logger.Warn("failing pipeline run left by a previous control plane", "run", run.ID, "error", cause)
	_ = h.failRun(run, cause)
}

// RunOrphanSweep sweeps right away, then on every tick, so runs left by a restart are picked up as soon as their runner returns.
func (h *PipelineHandler) RunOrphanSweep(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		h.SweepOrphans(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
