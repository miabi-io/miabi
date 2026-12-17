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
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/runners"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type fakeAdopter struct {
	mu          sync.Mutex
	actions     map[uint]runners.OrphanAction
	adopted     []uint
	abandoned   []uint
	dispatched  []uint
	dispatchErr error
}

func (f *fakeAdopter) Dispatch(_ context.Context, in runners.JobInputs, _ []string, _ uint) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dispatched = append(f.dispatched, in.Run.ID)
	return f.dispatchErr
}
func (f *fakeAdopter) WaitReason(runners.JobInputs) string { return "" }
func (f *fakeAdopter) ClassifyOrphan(run *models.PipelineRun, _ time.Time) runners.OrphanAction {
	return f.actions[run.ID]
}
func (f *fakeAdopter) Adopt(_ context.Context, runID uint, _ func() (runners.JobInputs, bool, error)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.adopted = append(f.adopted, runID)
	return nil
}
func (f *fakeAdopter) Abandon(run *models.PipelineRun) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.abandoned = append(f.abandoned, run.ID)
}

func (f *fakeAdopter) snapshot() (adopted, abandoned, dispatched []uint) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]uint(nil), f.adopted...), append([]uint(nil), f.abandoned...), append([]uint(nil), f.dispatched...)
}

// pipelineDefTable mirrors pipeline_definitions without the Postgres-only gen_random_uuid() default.
type pipelineDefTable struct {
	ID          uint `gorm:"primaryKey"`
	UID         string
	WorkspaceID uint
	Name        string
	Spec        string
	Enabled     bool
}

func (pipelineDefTable) TableName() string { return "pipeline_definitions" }

func orphanFixture(t *testing.T, fake *fakeAdopter) (*PipelineHandler, *repositories.PipelineRepository, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&pipelineDefTable{}, &models.PipelineRun{}, &models.PipelineStepRun{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := repositories.NewPipelineRepository(db)
	h := NewPipelineHandler(repo, nil, nil, nil, nil, nil, nil, nil)
	h.SetRunnerDispatch(fake, nil, "", nil, 0)
	return h, repo, db
}

func runningRun(t *testing.T, repo *repositories.PipelineRepository, runnerID *uint) *models.PipelineRun {
	t.Helper()
	run := &models.PipelineRun{WorkspaceID: 1, PipelineID: 1, Status: models.PipelineRunRunning, RunnerID: runnerID}
	if err := repo.CreateRun(run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	return run
}

func TestSweepOrphansAdoptsFailsAndLeaves(t *testing.T) {
	fake := &fakeAdopter{actions: map[uint]runners.OrphanAction{}}
	h, repo, _ := orphanFixture(t, fake)
	rid := uint(7)
	adopt, fail, leave := runningRun(t, repo, &rid), runningRun(t, repo, &rid), runningRun(t, repo, &rid)
	fake.actions[adopt.ID] = runners.OrphanAdopt
	fake.actions[fail.ID] = runners.OrphanFail
	fake.actions[leave.ID] = runners.OrphanLeave

	h.SweepOrphans(context.Background())

	deadline := time.Now().Add(5 * time.Second)
	for {
		if adopted, _, _ := fake.snapshot(); len(adopted) == 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	adopted, abandoned, _ := fake.snapshot()
	if len(adopted) != 1 || adopted[0] != adopt.ID {
		t.Fatalf("adopted = %v, want [%d]", adopted, adopt.ID)
	}
	if len(abandoned) != 1 || abandoned[0] != fail.ID {
		t.Fatalf("abandoned = %v, want [%d]", abandoned, fail.ID)
	}
	for id, want := range map[uint]models.PipelineRunStatus{fail.ID: models.PipelineRunFailed, leave.ID: models.PipelineRunRunning} {
		got, _ := repo.FindRunByID(id)
		if got.Status != want {
			t.Errorf("run %d status = %s, want %s", id, got.Status, want)
		}
	}
}

func TestRequeuedRunIsAdoptedNotDispatchedAgain(t *testing.T) {
	fake := &fakeAdopter{actions: map[uint]runners.OrphanAction{}}
	h, repo, db := orphanFixture(t, fake)
	def := &pipelineDefTable{UID: "p", WorkspaceID: 1, Name: "p", Enabled: true, Spec: "apiVersion: miabi.io/v1\nkind: Pipeline\nmetadata:\n  name: p\nsteps:\n  - name: s\n    image: alpine\n    run: echo hi\n"}
	if err := db.Create(def).Error; err != nil {
		t.Fatalf("create pipeline: %v", err)
	}
	rid := uint(7)
	run := &models.PipelineRun{WorkspaceID: 1, PipelineID: def.ID, Status: models.PipelineRunRunning, RunnerID: &rid}
	if err := repo.CreateRun(run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	payload, _ := json.Marshal(RunPipelinePayload{PipelineRunID: run.ID})
	if err := h.ProcessTask(context.Background(), asynq.NewTask(TypeRunPipeline, payload)); err != nil {
		t.Fatalf("process: %v", err)
	}
	adopted, _, dispatched := fake.snapshot()
	if len(dispatched) != 0 || len(adopted) != 1 {
		t.Fatalf("dispatched = %v adopted = %v, want the run adopted only", dispatched, adopted)
	}
}

func TestHandedOffRunStaysRunning(t *testing.T) {
	fake := &fakeAdopter{dispatchErr: runners.ErrHandedOff}
	h, repo, _ := orphanFixture(t, fake)
	run := runningRun(t, repo, nil)
	if err := h.dispatch(context.Background(), run, runners.JobInputs{Run: run}); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	got, _ := repo.FindRunByID(run.ID)
	if got.Status != models.PipelineRunRunning {
		t.Fatalf("status = %s, want running for the next control plane to adopt", got.Status)
	}
}
