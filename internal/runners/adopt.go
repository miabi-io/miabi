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

package runners

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/runner/proto"
)

// OrphanAction is what to do with a run marked running that no dispatch in this process owns.
type OrphanAction int

const (
	// OrphanLeave covers a run owned here, or whose runner is alive but connected to another control plane.
	OrphanLeave OrphanAction = iota
	OrphanAdopt
	OrphanFail
)

// The heartbeat refreshes LastSeenAt every 30s, so this much silence means no control plane holds the runner.
const runnerGoneAfter = resumeWindow + 2*heartbeatInterval

// ErrNotAdoptable explains why a run left by a previous control-plane process cannot be resumed.
type ErrNotAdoptable struct{ Reason string }

func (e ErrNotAdoptable) Error() string {
	return "the control plane restarted during this run and it could not be resumed: " + e.Reason
}

// ClassifyOrphan decides an unowned running run from the runner's live tunnel here and its last heartbeat anywhere.
func (d *Dispatcher) ClassifyOrphan(run *models.PipelineRun, now time.Time) OrphanAction {
	d.mu.Lock()
	_, owned := d.active[run.ID]
	d.mu.Unlock()
	if owned || run.RunnerID == nil {
		return OrphanLeave
	}
	if d.sessions.Connected(*run.RunnerID) {
		return OrphanAdopt
	}
	// Right after a restart every runner is still reconnecting, so silence says nothing yet.
	if now.Sub(d.started) < runnerGoneAfter {
		return OrphanLeave
	}
	rn, err := d.runners.Get(*run.RunnerID)
	if err != nil || rn.LastSeenAt == nil || now.Sub(*rn.LastSeenAt) > runnerGoneAfter {
		return OrphanFail
	}
	return OrphanLeave
}

// Adopt resumes a run a previous process dispatched; load must re-read the run after the claim and report false once it is terminal.
func (d *Dispatcher) Adopt(ctx context.Context, runID uint, load func() (JobInputs, bool, error)) error {
	if !d.claim(runID) {
		return ErrRunClaimed
	}
	defer d.unclaim(runID)
	in, live, err := load()
	if err != nil || !live {
		return err
	}
	run := in.Run
	defer func() {
		if !shuttingDown(ctx) {
			d.Abandon(run)
		}
	}()

	if run.RunnerID == nil {
		return ErrNotAdoptable{Reason: "it was never handed to a runner"}
	}
	rn, err := d.runners.Get(*run.RunnerID)
	if err != nil {
		return ErrNotAdoptable{Reason: fmt.Sprintf("runner %d no longer exists", *run.RunnerID)}
	}
	if !resumable(rn.Features) {
		return ErrNotAdoptable{Reason: fmt.Sprintf("runner %s does not support resuming jobs; upgrade it", rn.Name)}
	}
	sess, ok := d.sessions.Session(rn.ID)
	if !ok {
		return ErrRunnerOffline
	}

	spec, mask := BuildJobSpec(in)
	if secretMask, err := resolveJobSecrets(d.secrets, run.WorkspaceID, &spec); err == nil {
		mask = append(mask, secretMask...)
	}
	// The replay starts from the first frame, so viewers must drop what they already show.
	d.publish(run.ID, "reset", "")
	d.publish(run.ID, "log", fmt.Sprintf("the control plane restarted; resuming the job on runner %s…", rn.Name))
	logger.Info("adopting pipeline run left by a previous control plane", "run", run.ID, "runner", rn.Name)

	resume := proto.JobSpec{JobKey: pipelineJobKey(run.ID), Resume: &proto.Resume{}}
	js, err := openJobStream(ctx, d.sessions, rn.ID, sess, resume, func(line string) { d.publish(run.ID, "log", line) })
	if err != nil {
		return err
	}
	defer js.Close()
	meta := dispatchMeta{runnerName: rn.Name, repository: in.Repository, appID: in.AppID, mask: mask}
	_, err = d.processFrames(ctx, js, run, in.Steps, meta)
	if err != nil && shuttingDown(ctx) {
		return ErrHandedOff
	}
	return err
}

// Abandon frees what a dead dispatch held: the runner lease and the job credentials.
func (d *Dispatcher) Abandon(run *models.PipelineRun) {
	_ = d.runners.ReleaseRun(models.LeaseKindPipeline, run.ID)
	d.minter.RevokeRun(run.WorkspaceID, run.ID)
}

// IsNotAdoptable reports whether err means the run must be failed rather than retried.
func IsNotAdoptable(err error) bool {
	var e ErrNotAdoptable
	return errors.As(err, &e)
}
