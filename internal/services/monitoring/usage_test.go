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

package monitoring

import (
	"context"
	"errors"
	"testing"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type usageEngine struct{ docker.Client }

func (usageEngine) StatsOnce(_ context.Context, id string) (docker.StatsSample, error) {
	if id == "gone" {
		return docker.StatsSample{}, errors.New("no such container")
	}
	return docker.StatsSample{CPUPercent: 60, MemoryUsage: 100, MemoryLimit: 400, MemoryPercent: 25, NetworkRxBytes: 1, NetworkTxBytes: 2}, nil
}

func (e usageEngine) StreamStats(ctx context.Context, id string, sink func(docker.StatsSample) error) error {
	x, err := e.StatsOnce(ctx, id)
	if err != nil {
		return err
	}
	for sink(x) == nil {
	}
	return nil
}

type usageNodes struct{ tasks []string }

func (usageNodes) For(uint) (docker.Client, error) { return usageEngine{}, nil }

func (n usageNodes) ForServiceTasks(context.Context, uint, string) ([]docker.StatsTarget, error) {
	var out []docker.StatsTarget
	for _, id := range n.tasks {
		out = append(out, docker.StatsTarget{Client: usageEngine{}, ContainerID: id})
	}
	return out, nil
}

func usageService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// Hand-written because SQLite has no gen_random_uuid(), the default of every uid column.
	for _, ddl := range []string{
		`CREATE TABLE applications (id INTEGER PRIMARY KEY, workspace_id INTEGER, name TEXT, status TEXT, cluster_id INTEGER, server_id INTEGER, runtime_kind TEXT, replicas INTEGER, deleted_at DATETIME)`,
		`CREATE TABLE releases (id INTEGER PRIMARY KEY, application_id INTEGER, deployment_id INTEGER, container_id TEXT, active BOOLEAN, replicated BOOLEAN)`,
		`CREATE TABLE app_replicas (id INTEGER PRIMARY KEY, application_id INTEGER, deployment_id INTEGER, slot INTEGER, canary BOOLEAN DEFAULT false, server_id INTEGER, container_id TEXT, alias TEXT, desired_state TEXT, state TEXT)`,
		`CREATE TABLE app_env_vars (id INTEGER PRIMARY KEY, application_id INTEGER)`,
		`CREATE TABLE app_ports (id INTEGER PRIMARY KEY, application_id INTEGER)`,
		`CREATE TABLE networks (id INTEGER PRIMARY KEY, deleted_at DATETIME)`,
		`CREATE TABLE application_networks (application_id INTEGER, network_id INTEGER)`,
		`CREATE TABLE volume_mounts (id INTEGER PRIMARY KEY, application_id INTEGER)`,
		`INSERT INTO applications (id, workspace_id, name, status, runtime_kind, replicas) VALUES (1, 1, 'replicated', 'running', 'container', 3), (2, 1, 'single', 'running', 'container', 1), (3, 1, 'service', 'running', 'service', 2)`,
		`INSERT INTO releases (application_id, deployment_id, container_id, active, replicated) VALUES (1, 1, '', true, true), (2, 2, 'one', true, false)`,
		`INSERT INTO app_replicas (id, application_id, deployment_id, slot, server_id, container_id, alias, desired_state, state) VALUES
			(1, 1, 1, 0, 1, 'a', 'r0', 'running', 'running'), (2, 1, 1, 1, 1, 'b', 'r1', 'running', 'running'),
			(3, 1, 1, 2, 1, 'gone', 'r2', 'running', 'running'), (4, 1, 1, 3, 1, 'd', 'r3', 'running', 'unhealthy')`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}
	s := NewService(repositories.NewApplicationRepository(db), repositories.NewReleaseRepository(db), nil, nil, nil,
		repositories.NewMetricRepository(db), usageNodes{tasks: []string{"t1", "t2"}})
	s.SetReplicas(repositories.NewAppReplicaRepository(db))
	if err := db.AutoMigrate(&models.MetricSample{}); err != nil {
		t.Fatal(err)
	}
	return s, db
}

func TestAppMetricsAddsUpReplicas(t *testing.T) {
	s, _ := usageService(t)
	for name, tc := range map[string]struct {
		app, replica uint
		containers   int
		memory       uint64
		cpu          float64
	}{
		"replicated":  {app: 1, containers: 2, memory: 200, cpu: 120},
		"one replica": {app: 1, replica: 1, memory: 100, cpu: 60},
		"single":      {app: 2, memory: 100, cpu: 60},
		"service":     {app: 3, containers: 2, memory: 200, cpu: 120},
	} {
		got, err := s.AppMetrics(context.Background(), 1, tc.app, tc.replica)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got.Containers != tc.containers || got.MemoryUsage != tc.memory || got.CPUPercent != tc.cpu || got.MemoryPercent != 25 {
			t.Errorf("%s: got %+v", name, got)
		}
	}
	if _, err := s.AppMetrics(context.Background(), 2, 1, 0); !errors.Is(err, ErrNoActiveContainer) {
		t.Errorf("another workspace: got %v, want ErrNoActiveContainer", err)
	}

	stop := errors.New("stop")
	var streamed docker.StatsSample
	if err := s.StreamAppMetrics(context.Background(), 1, 1, 0, func(x docker.StatsSample) error {
		streamed = x
		return stop
	}); err != nil || streamed.MemoryUsage != 200 {
		t.Errorf("stream: got %+v, %v", streamed, err)
	}
}

func TestScrapeRecordsEveryRuntime(t *testing.T) {
	s, db := usageService(t)
	s.scrapeOnce(context.Background())
	var rows []models.MetricSample
	if err := db.Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	got := map[uint]uint64{}
	for _, r := range rows {
		got[r.ApplicationID] += r.MemoryBytes
	}
	if len(rows) != 3 || got[1] != 200 || got[2] != 100 || got[3] != 200 {
		t.Errorf("recorded memory per app = %v in %d rows, want 200, 100 and 200 in 3", got, len(rows))
	}
}
