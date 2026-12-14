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
package application

import (
	"context"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
)

func TestSummarize(t *testing.T) {
	container := &models.Application{RuntimeKind: models.RuntimeContainer}
	service := &models.Application{RuntimeKind: models.RuntimeService}
	cases := []struct {
		name               string
		app                *models.Application
		ls                 LiveStatus
		ready, desired, rc int
	}{
		{"running container", container, LiveStatus{Status: "running", Running: true, RestartCount: 2}, 1, 1, 2},
		{"unhealthy container is not ready", container, LiveStatus{Status: "unhealthy", Running: true, Health: "unhealthy"}, 0, 1, 0},
		{"crashed container", container, LiveStatus{Status: "exited"}, 0, 1, 0},
		{"stopped container wants nothing", container, LiveStatus{Status: "stopped"}, 0, 0, 0},
		{"converging service", service, LiveStatus{Status: "starting", Running: true, ServiceReplicas: 3, ServiceRunningTasks: 2}, 2, 3, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := summarize(c.app, c.ls)
			if got.Ready != c.ready || got.Desired != c.desired || got.RestartCount != c.rc || got.Status != c.ls.Status {
				t.Fatalf("got %+v, want ready %d desired %d restarts %d status %s", got, c.ready, c.desired, c.rc, c.ls.Status)
			}
		})
	}
}

type liveEngine struct {
	docker.Client
	stats int
}

func (e *liveEngine) InspectContainer(ctx context.Context, id string) (docker.Container, error) {
	if id == "hang" {
		<-ctx.Done()
		return docker.Container{}, ctx.Err()
	}
	return docker.Container{State: "running", RestartCount: 4}, nil
}

func (e *liveEngine) StatsOnce(context.Context, string) (docker.StatsSample, error) {
	e.stats++
	return docker.StatsSample{}, nil
}

func TestLiveSummariesMarksSlowAppsUnknownAndSkipsStats(t *testing.T) {
	s, db, _ := intentService(t)
	db.Exec(`INSERT INTO applications (id, workspace_id, name, current_release_id, status) VALUES (2, 1, 'stuck', 2, 'running')`)
	db.Exec(`INSERT INTO releases (id, application_id, container_id, active) VALUES (2, 2, 'hang', true)`)
	engine := &liveEngine{}
	s.clients = singleNode{engine}
	old := liveListTimeout
	liveListTimeout = 200 * time.Millisecond
	t.Cleanup(func() { liveListTimeout = old })

	apps := []models.Application{*findApp(t, s), {ID: 2, Status: models.AppStatusRunning, RuntimeKind: models.RuntimeContainer}}
	start := time.Now()
	got := s.LiveSummaries(context.Background(), apps)
	if time.Since(start) > 2*time.Second {
		t.Fatalf("took %s, the timeout did not bound the list", time.Since(start))
	}
	if web := got[1]; web.Status != "running" || web.Ready != 1 || web.Desired != 1 || web.RestartCount != 4 {
		t.Fatalf("web: %+v", web)
	}
	if stuck := got[2]; stuck.Status != "unknown" {
		t.Fatalf("stuck: %+v", stuck)
	}
	if engine.stats != 0 {
		t.Fatalf("list asked for stats %d times", engine.stats)
	}
}
