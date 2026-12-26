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
	"sync"
	"time"

	"github.com/miabi-io/miabi/internal/models"
)

const liveListConcurrency = 8

var liveListTimeout = 4 * time.Second

type LiveSummary struct {
	Status        string `json:"status"`
	Health        string `json:"health,omitempty"`
	Ready         int    `json:"ready"`
	Desired       int    `json:"desired"`
	RestartCount  int    `json:"restart_count"`
	UptimeSeconds int64  `json:"uptime_seconds"`
}

// LiveSummaries inspects apps in parallel without stats; an app whose engine does not answer in time is "unknown", never "no_container".
func (s *Service) LiveSummaries(ctx context.Context, apps []models.Application) map[uint]LiveSummary {
	ctx, cancel := context.WithTimeout(ctx, liveListTimeout)
	defer cancel()
	out := make(map[uint]LiveSummary, len(apps))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, liveListConcurrency)
	for i := range apps {
		app := &apps[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				mu.Lock()
				out[app.ID] = LiveSummary{Status: "unknown"}
				mu.Unlock()
				return
			}
			sum := summarize(app, s.observedStatus(ctx, app, false))
			if ctx.Err() != nil {
				sum = LiveSummary{Status: "unknown"}
			}
			mu.Lock()
			out[app.ID] = sum
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

func summarize(app *models.Application, ls LiveStatus) LiveSummary {
	sum := LiveSummary{
		Status:        ls.Status,
		Health:        ls.Health,
		RestartCount:  ls.RestartCount,
		UptimeSeconds: ls.UptimeSeconds,
	}
	if app.RuntimeKind == models.RuntimeService || ls.ServiceReplicas > 0 {
		sum.Ready, sum.Desired = int(ls.ServiceRunningTasks), int(ls.ServiceReplicas)
		return sum
	}
	if ls.Status != "stopped" {
		sum.Desired = 1
	}
	if ls.Running && ls.Status == "running" {
		sum.Ready = 1
	}
	return sum
}
