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

package replicaset

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

// Clients resolves node engines. Implemented by nodes.Clients.
type Clients interface {
	For(serverID uint) (docker.Client, error)
}

type Cluster interface {
	IsSwarm(clusterID uint) bool
	Manager(ctx context.Context, clusterID uint) (docker.Client, error)
}

type Pools interface {
	PoolConstraints(workspaceID, clusterID uint) []string
}

type GPUs interface {
	FreeCards(ctx context.Context, app *models.Application, serverID uint) (free int, offers bool)
}

var ErrManagerDown = errors.New("the location's Swarm manager is not answering, so no replica can start until it is back")

// Planner chooses nodes from a snapshot taken at the moment of asking.
type Planner struct {
	Servers  *repositories.ServerRepository
	Replicas *repositories.AppReplicaRepository
	Volumes  *repositories.VolumeRepository
	Clusters *repositories.ClusterRepository
	Clients  Clients
	Cluster  Cluster
	Pools    Pools
	GPUs     GPUs
}

// Pick returns the node for one more replica of app, avoiding the given nodes when any other fits.
func (p *Planner) Pick(ctx context.Context, app *models.Application, image string, avoid ...uint) (uint, error) {
	nodes, err := p.nodes(ctx, app, image)
	if err != nil {
		return 0, err
	}
	req := p.request(app)
	if len(avoid) > 0 {
		others := make([]Node, 0, len(nodes))
		for _, n := range nodes {
			if !contains(avoid, n.ID) {
				others = append(others, n)
			}
		}
		if placed, err := Schedule(req, 1, others); err == nil && len(placed) == 1 {
			return placed[0], nil
		}
	}
	placed, err := Schedule(req, 1, nodes)
	if err != nil {
		return 0, err
	}
	return placed[0], nil
}

func contains(ids []uint, id uint) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

func (p *Planner) request(app *models.Application) Request {
	req := Request{
		ServerID: app.PinnedServerID, NanoCPUs: app.NanoCPUs, MemoryBytes: app.MemoryBytes, GPUs: app.GPUCount,
		Constraints: append([]string{}, app.PlacementConstraints...),
	}
	if p.Pools != nil {
		req.Constraints = append(req.Constraints, p.Pools.PoolConstraints(app.WorkspaceID, app.ClusterID)...)
	}
	if p.Volumes != nil {
		for _, v := range p.Volumes.NodeLocalOf(app) {
			req.Volumes = append(req.Volumes, VolumePin{Volume: v.Name, ServerID: v.ServerID})
		}
	}
	return req
}

func (p *Planner) clusterID(id uint) uint {
	if id != models.DefaultClusterID || p.Clusters == nil {
		return id
	}
	if c, err := p.Clusters.FindDefault(); err == nil {
		return c.ID
	}
	return id
}

func (p *Planner) runsSwarm(clusterID uint) bool {
	if p.Clusters == nil {
		return false
	}
	c, err := p.Clusters.FindByID(clusterID)
	return err == nil && c.Mode == models.ClusterModeSwarm
}

func (p *Planner) nodes(ctx context.Context, app *models.Application, image string) ([]Node, error) {
	servers, err := p.Servers.List()
	if err != nil {
		return nil, fmt.Errorf("list nodes: %w", err)
	}
	reserved, err := p.Replicas.Reservations()
	if err != nil {
		return nil, fmt.Errorf("sum replica reservations: %w", err)
	}
	limits, err := p.Replicas.SingleLimits()
	if err != nil {
		return nil, fmt.Errorf("sum container limits: %w", err)
	}
	rows, err := p.Replicas.ListByApp(app.ID)
	if err != nil {
		return nil, fmt.Errorf("list replicas: %w", err)
	}
	mine := map[uint]int{}
	for i := range rows {
		// The release being replaced is on its way out, so spreading around it would leave the new one uneven.
		if app.ReplicaDeploymentID != 0 && rows[i].DeploymentID != app.ReplicaDeploymentID {
			continue
		}
		if rows[i].ServerID != nil && rows[i].DesiredState == models.ReplicaDesiredRunning {
			mine[*rows[i].ServerID]++
		}
	}

	cluster := p.clusterID(app.ClusterID)
	swarm := p.Cluster != nil && p.Cluster.IsSwarm(app.ClusterID)
	// IsSwarm is also false while the manager is down, when a replica would start without the shared networks.
	if !swarm && p.runsSwarm(cluster) {
		return nil, ErrManagerDown
	}
	members, tasks := map[string]docker.SwarmNode{}, map[string]repositories.NodeCommitment{}
	if swarm {
		members, tasks = p.swarmState(ctx, app.ClusterID)
	}

	var out []Node
	for i := range servers {
		srv := &servers[i]
		if p.clusterID(srv.ClusterID) != cluster {
			continue
		}
		// Without the overlay, a replica elsewhere could reach neither the gateway nor the workspace's networks.
		if !swarm && srv.ID != app.ServerID && (app.ServerID != 0 || !srv.IsLocal) {
			continue
		}
		n := Node{
			ID: srv.ID, Name: srv.Name, SwarmID: srv.SwarmNodeID, Labels: srv.Labels,
			Schedulable: srv.Schedulable, Cordoned: srv.Cordoned || srv.Draining,
			NanoCPUs: int64(srv.CPUCores) * 1e9, MemoryBytes: srv.MemoryBytes, AppReplicas: mine[srv.ID],
		}
		for _, c := range reserved {
			if c.ServerID == srv.ID {
				n.ReservedNanoCPUs, n.ReservedMemoryBytes = c.CPU, c.Mem
			}
		}
		for _, c := range limits {
			if c.ServerID == srv.ID || (c.ServerID == 0 && srv.IsLocal) {
				n.OtherNanoCPUs += c.CPU
				n.OtherMemoryBytes += c.Mem
			}
		}
		dc, cerr := p.Clients.For(srv.ID)
		n.Online = cerr == nil
		if swarm {
			m, ok := members[srv.SwarmNodeID]
			// An empty list means the manager did not answer, which says nothing about this node.
			if len(members) > 0 && (!ok || m.State != "ready") {
				n.Online = false
			}
			if ok {
				n.Hostname, n.Role, n.OS, n.Arch = m.Hostname, m.Role, m.OS, m.Arch
				n.Cordoned = n.Cordoned || m.Availability != "active"
			}
			t := tasks[srv.SwarmNodeID]
			n.ReservedNanoCPUs += t.CPU
			n.ReservedMemoryBytes += t.Mem
		}
		if n.Online {
			if has, err := dc.ImageExists(ctx, image); err == nil {
				n.HasImage = has
			}
			if p.GPUs != nil {
				n.FreeGPUs, n.OffersGPUs = p.GPUs.FreeCards(ctx, app, srv.ID)
			}
		}
		out = append(out, n)
	}
	return out, nil
}

func (p *Planner) swarmState(ctx context.Context, clusterID uint) (map[string]docker.SwarmNode, map[string]repositories.NodeCommitment) {
	members, tasks := map[string]docker.SwarmNode{}, map[string]repositories.NodeCommitment{}
	mgr, err := p.Cluster.Manager(ctx, clusterID)
	if err != nil {
		return members, tasks
	}
	nodes, err := mgr.SwarmNodes(ctx)
	if err != nil {
		return members, tasks
	}
	for _, n := range nodes {
		members[n.ID] = n
	}
	if list, err := mgr.SwarmTasks(ctx, ""); err == nil {
		for _, t := range list {
			// A finished task keeps its row but no longer holds its reservation.
			if !strings.EqualFold(t.DesiredState, "running") {
				continue
			}
			c := tasks[t.NodeID]
			c.CPU += t.ReservedNanoCPUs
			c.Mem += t.ReservedMemoryBytes
			tasks[t.NodeID] = c
		}
	}
	return members, tasks
}
