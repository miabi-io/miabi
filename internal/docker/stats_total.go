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

package docker

import (
	"context"
	"errors"
	"sync"
	"time"
)

const statsReadTimeout = 5 * time.Second

// StatsTarget is a container and the engine that can read it.
type StatsTarget struct {
	Client      Client
	ContainerID string
}

type StatsReader func(ctx context.Context, dc Client, containerID string) (StatsSample, error)

func ReadStatsOnce(ctx context.Context, dc Client, containerID string) (StatsSample, error) {
	return dc.StatsOnce(ctx, containerID)
}

// TotalStats adds up the targets it can read, with memory as a share of all their limits; it fails only when none answers.
func TotalStats(ctx context.Context, targets []StatsTarget, read StatsReader) (StatsSample, error) {
	samples := make([]StatsSample, len(targets))
	errs := make([]error, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Go(func() {
			rctx, cancel := context.WithTimeout(ctx, statsReadTimeout)
			defer cancel()
			samples[i], errs[i] = read(rctx, t.Client, t.ContainerID)
		})
	}
	wg.Wait()
	var total StatsSample
	for i, s := range samples {
		if errs[i] != nil {
			continue
		}
		total.Containers++
		total.CPUPercent += s.CPUPercent
		total.MemoryUsage += s.MemoryUsage
		total.MemoryLimit += s.MemoryLimit
		total.NetworkRxBytes += s.NetworkRxBytes
		total.NetworkTxBytes += s.NetworkTxBytes
	}
	if total.Containers == 0 {
		return StatsSample{}, errors.Join(errs...)
	}
	if total.MemoryLimit > 0 {
		total.MemoryPercent = float64(total.MemoryUsage) / float64(total.MemoryLimit) * 100
	}
	return total, nil
}
