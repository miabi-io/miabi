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
	"cmp"
	"context"
	"slices"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/node"
)

// ReleaseHealth reports one release's runtime state, so a stable and a canary release can be shown side by side.
func (s *Service) ReleaseHealth(ctx context.Context, app *models.Application, rel *models.Release) models.ReleaseHealth {
	h := models.ReleaseHealth{Status: string(app.Status)}
	if app.RuntimeKind == models.RuntimeService {
		mgr, err := s.swarmManager(ctx, app)
		if err != nil {
			return h
		}
		target := node.AppAlias(app)
		if rel != nil && rel.ContainerID != "" {
			target = rel.ContainerID
		}
		st, err := mgr.ServiceInspect(ctx, target)
		if err != nil {
			h.Status = "no_container"
			return h
		}
		h.Running, h.Desired = st.RunningTasks, st.Replicas
		h.Replicas = s.taskReplicas(st.Tasks)
		switch {
		case app.Status.StopIntended() || st.Replicas == 0:
			h.Status = "stopped"
		case st.RunningTasks >= st.Replicas:
			h.Status = "running"
		default:
			h.Status = "starting"
		}
		return h
	}
	if rel != nil && rel.Replicated && s.replicas != nil {
		h.Running, h.Desired, _, h.Status = s.replicaSummary(app, rel)
		h.Replicas = s.releaseReplicas(app, app.CanaryReleaseID != nil && *app.CanaryReleaseID == rel.ID)
		return h
	}
	if rel == nil || rel.ContainerID == "" {
		h.Status = "no_container"
		return h
	}
	if !app.Status.StopIntended() {
		h.Desired = 1
	}
	c, err := s.eng(app).InspectContainer(ctx, rel.ContainerID)
	if err != nil {
		h.Status = "no_container"
		return h
	}
	if c.State == "running" {
		h.Running = 1
	}
	h.Status = deriveLiveStatus(c.State, c.Health, c.Restarting || c.State == "restarting", app.Status.StopIntended())
	return h
}

func (s *Service) taskReplicas(tasks []docker.ServiceTask) []models.ReleaseReplica {
	out := make([]models.ReleaseReplica, 0, len(tasks))
	for _, t := range tasks {
		r := models.ReleaseReplica{Number: t.Slot, State: t.State, Message: t.Error, Serving: t.State == "running"}
		if t.NodeID != "" {
			r.Node = s.swarmNodeName(t.NodeID)
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b models.ReleaseReplica) int { return cmp.Compare(a.Number, b.Number) })
	return out
}

// A rollout serves stable traffic from two releases at once, so the group is read by role rather than by deployment.
func (s *Service) releaseReplicas(app *models.Application, canary bool) []models.ReleaseReplica {
	rows, err := s.Replicas(app)
	if err != nil {
		return nil
	}
	out := make([]models.ReleaseReplica, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		if r.Canary != canary || r.DesiredState != models.ReplicaDesiredRunning {
			continue
		}
		out = append(out, models.ReleaseReplica{
			Number: r.Slot + 1, Node: r.NodeName, State: string(r.State), Message: r.Message, Release: r.Release, Alias: r.Alias,
		})
	}
	return out
}
