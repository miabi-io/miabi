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

package proxyguard

import (
	"context"
	"errors"
	"sync"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/cluster"
	"github.com/miabi-io/miabi/internal/services/nodeguard"
)

// ErrClusterNotFound is returned for an unknown cluster.
var ErrClusterNotFound = errors.New("cluster not found")

// ClusterManagedError refuses to turn one node off while its whole cluster is isolated.
type ClusterManagedError struct{}

func (ClusterManagedError) Error() string {
	return "tenant isolation is on for this node's whole cluster; turn it off on the cluster"
}

func (ClusterManagedError) Code() string { return "PROXY_ISOLATION_CLUSTER_MANAGED" }

type clusters interface {
	FindByID(id uint) (*models.Cluster, error)
	UpdateColumns(id uint, cols map[string]any) error
}

// ClusterStatus is isolation across a cluster: the policy, and where each node stands.
type ClusterStatus struct {
	// Enabled also covers nodes that join later.
	Enabled bool `json:"enabled"`
	// SharedOverlay means routed apps also share the swarm ingress overlay, which is not filtered.
	SharedOverlay bool         `json:"shared_overlay"`
	Nodes         []NodeStatus `json:"nodes"`
}

// NodeStatus is one node's isolation, named for a list.
type NodeStatus struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
	Status
}

func (s *Service) clusterIsolated(id uint) bool {
	c, err := s.d.Clusters.FindByID(id)
	return err == nil && c.ProxyIsolationEnabled
}

// followCluster turns a node on when its cluster is isolated and nothing on the node blocks it.
func (s *Service) followCluster(srv *models.Server) error {
	if srv.ProxyIsolationEnabled || !s.clusterIsolated(srv.ClusterID) {
		return nil
	}
	blockers, err := s.blockers(srv)
	if err != nil || len(blockers) > 0 {
		return err
	}
	if err := s.d.Servers.SetProxyIsolation(srv.ID, true); err != nil {
		return err
	}
	srv.ProxyIsolationEnabled = true
	logger.Info("proxy guard: node follows its cluster", "node", srv.Name)
	return nil
}

func (s *Service) clusterNodes(id uint) (*models.Cluster, []models.Server, error) {
	c, err := s.d.Clusters.FindByID(id)
	if err != nil {
		return nil, nil, ErrClusterNotFound
	}
	all, err := s.d.Servers.List()
	if err != nil {
		return nil, nil, err
	}
	nodes := []models.Server{}
	for i := range all {
		if all[i].ClusterID == id {
			nodes = append(nodes, all[i])
		}
	}
	return c, nodes, nil
}

// ClusterStatus reports every node of a cluster, asking them all at once.
func (s *Service) ClusterStatus(ctx context.Context, id uint) (*ClusterStatus, error) {
	c, nodes, err := s.clusterNodes(id)
	if err != nil {
		return nil, err
	}
	out := &ClusterStatus{Enabled: c.ProxyIsolationEnabled, SharedOverlay: c.Mode == models.ClusterModeSwarm, Nodes: make([]NodeStatus, len(nodes))}
	errs := make([]error, len(nodes))
	var wg sync.WaitGroup
	for i := range nodes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, err := s.Status(ctx, nodes[i].ID)
			if err != nil {
				errs[i] = err
				return
			}
			out.Nodes[i] = NodeStatus{ID: nodes[i].ID, Name: nodes[i].Label(), Status: *st}
		}()
	}
	wg.Wait()
	return out, errors.Join(errs...)
}

// SetClusterEnabled sets the cluster's policy and applies it to its nodes; a blocked or offline node follows later.
func (s *Service) SetClusterEnabled(ctx context.Context, id uint, enabled bool) error {
	_, nodes, err := s.clusterNodes(id)
	if err != nil {
		return err
	}
	if err := s.d.Clusters.UpdateColumns(id, map[string]any{"proxy_isolation_enabled": enabled}); err != nil {
		return err
	}
	nodeguard.OnNodes(ctx, nodes, func(ctx context.Context, srv *models.Server) {
		var blocked *BlockedError
		if err := s.SetEnabled(ctx, srv.ID, enabled); err != nil && !errors.As(err, &blocked) {
			logger.Warn("proxy guard: could not switch node", "node", srv.Name, "enabled", enabled, "error", err)
		}
	})
	return nil
}

// Gap is a node that should be isolated and is not.
type Gap struct {
	NodeID uint
	Name   string
	Reason string
	// Unreachable nodes cannot be judged either way.
	Unreachable bool
}

// Gaps lists the nodes whose isolation is switched on, alone or by their cluster, but not in effect.
func (s *Service) Gaps(ctx context.Context) ([]Gap, error) {
	servers, err := s.d.Servers.List()
	if err != nil {
		return nil, err
	}
	found := make([]*Gap, len(servers))
	errs := make([]error, len(servers))
	var wg sync.WaitGroup
	for i := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			found[i], errs[i] = s.gap(ctx, &servers[i])
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	out := []Gap{}
	for _, g := range found {
		if g != nil {
			out = append(out, *g)
		}
	}
	return out, nil
}

func (s *Service) gap(ctx context.Context, srv *models.Server) (*Gap, error) {
	c, err := s.d.Clusters.FindByID(srv.ClusterID)
	if err != nil {
		return nil, err
	}
	if !srv.ProxyIsolationEnabled && !c.ProxyIsolationEnabled {
		return nil, nil
	}
	g := &Gap{NodeID: srv.ID, Name: srv.Label()}
	if _, err := s.d.Clients.For(srv.ID); err != nil || (!srv.IsLocal && srv.Status == models.ServerStatusOffline) {
		g.Unreachable = true
		return g, nil
	}
	st, err := s.Status(ctx, srv.ID)
	if err != nil {
		return nil, err
	}
	switch {
	case st.State == StateApplied:
		return nil, nil
	case st.State == StateWaiting && !hasGateway(c, srv):
		// Such a node waits forever by design, so an alert could never clear.
		return nil, nil
	case st.State != StateOff:
		g.Reason = st.Reason
	case len(st.Blockers) > 0:
		g.Reason = "it waits for " + blockerNames(st.Blockers) + " to be changed"
	default:
		g.Reason = "it has not been turned on yet"
	}
	return g, nil
}

// hasGateway is false only for swarm members served by a gateway on another node.
func hasGateway(c *models.Cluster, srv *models.Server) bool {
	return c.Mode != models.ClusterModeSwarm || c.IngressNode() == srv.ID || cluster.IsAdditionalGateway(c, srv)
}
