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

package maintenance

import (
	"slices"

	"github.com/hibiken/asynq"
)

// Asynq pauses queues in Redis, so a pause made by one process holds every worker.
type Asynq struct {
	*asynq.Inspector
	// Names are the queues reported in the pre-flight, in priority order.
	Names []string
}

func (a Asynq) Queues() ([]QueueStats, error) {
	out := make([]QueueStats, 0, len(a.Names))
	known, err := a.Inspector.Queues()
	if err != nil {
		return nil, err
	}
	for _, name := range a.Names {
		st := QueueStats{Name: name, Held: slices.Contains(PausedQueues, name)}
		if slices.Contains(known, name) {
			info, err := a.GetQueueInfo(name)
			if err != nil {
				return nil, err
			}
			st.Pending, st.Active, st.Paused = info.Pending, info.Active, info.Paused
		}
		out = append(out, st)
	}
	return out, nil
}
