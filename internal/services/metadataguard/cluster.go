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

package metadataguard

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/nodeguard"
)

// State is whether a node's rules are in effect.
type State string

const (
	StateOff         State = "off"
	StateApplied     State = "applied"
	StateFailed      State = "failed"
	StateUnsupported State = "unsupported"
	// StateUnknown means the node or its helper did not answer.
	StateUnknown State = "unknown"
)

// ErrClusterNotFound is returned for an unknown cluster.
var ErrClusterNotFound = errors.New("cluster not found")

// EnvManagedError refuses a change that MIABI_METADATA_GUARD would override.
type EnvManagedError struct{}

func (EnvManagedError) Error() string {
	return "the metadata guard is set by MIABI_METADATA_GUARD; remove it from the server's environment to choose per cluster"
}

func (EnvManagedError) Code() string { return "METADATA_GUARD_ENV_MANAGED" }

// ClusterStatus is the guard across a cluster.
type ClusterStatus struct {
	Enabled bool `json:"enabled"`
	// EnvManaged means MIABI_METADATA_GUARD decides, for every cluster.
	EnvManaged bool         `json:"env_managed"`
	Nodes      []NodeStatus `json:"nodes"`
}

// NodeStatus is the guard on one node.
type NodeStatus struct {
	ID     uint   `json:"id"`
	Name   string `json:"name"`
	State  State  `json:"state"`
	Reason string `json:"reason,omitempty"`
	// Dropped counts packets dropped since the rules were last loaded.
	Dropped int64 `json:"dropped"`
}

func (s *Service) clusterNodes(id uint) ([]models.Server, error) {
	if _, err := s.clusters.FindByID(id); err != nil {
		return nil, ErrClusterNotFound
	}
	all, err := s.servers.List()
	if err != nil {
		return nil, err
	}
	nodes := []models.Server{}
	for i := range all {
		if all[i].ClusterID == id {
			nodes = append(nodes, all[i])
		}
	}
	return nodes, nil
}

// ClusterStatus reports every node of a cluster, asking them all at once.
func (s *Service) ClusterStatus(ctx context.Context, id uint) (*ClusterStatus, error) {
	nodes, err := s.clusterNodes(id)
	if err != nil {
		return nil, err
	}
	enabled, err := s.wanted(id)
	if err != nil {
		return nil, err
	}
	out := &ClusterStatus{Enabled: enabled, EnvManaged: s.forced != nil, Nodes: make([]NodeStatus, len(nodes))}
	var wg sync.WaitGroup
	for i := range nodes {
		out.Nodes[i] = NodeStatus{ID: nodes[i].ID, Name: nodes[i].Label(), State: StateOff}
		if !enabled {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.readNode(ctx, &out.Nodes[i])
		}()
	}
	wg.Wait()
	return out, nil
}

const statusCommand = "chroot /host nft --version >/dev/null 2>&1 || echo state=unsupported; " +
	"chroot /host nft list table inet " + Table + " 2>/dev/null && echo state=applied"

func (s *Service) readNode(ctx context.Context, st *NodeStatus) {
	st.State = StateUnknown
	dc, err := s.clients.For(st.ID)
	if err != nil {
		st.Reason = "the node is not reachable"
		return
	}
	out, err := nodeguard.Query(ctx, dc, ContainerName, statusCommand)
	if err != nil {
		st.Reason = "the helper container is not answering"
		return
	}
	parseStatus(out, st)
}

var droppedPackets = regexp.MustCompile(`counter packets (\d+)`)

func parseStatus(out string, st *NodeStatus) {
	switch {
	case strings.Contains(out, "state=unsupported"):
		st.State, st.Reason = StateUnsupported, "nft is not installed on the host"
	case strings.Contains(out, "state=applied"):
		st.State = StateApplied
	default:
		st.State, st.Reason = StateFailed, "the rules are not loaded"
	}
	for _, m := range droppedPackets.FindAllStringSubmatch(out, -1) {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		st.Dropped += n
	}
}

// SetClusterEnabled switches the guard for a cluster's nodes; an offline node follows when it reconnects.
func (s *Service) SetClusterEnabled(ctx context.Context, id uint, enabled bool) error {
	if s.forced != nil {
		return EnvManagedError{}
	}
	nodes, err := s.clusterNodes(id)
	if err != nil {
		return err
	}
	if err := s.clusters.UpdateColumns(id, map[string]any{"metadata_guard_enabled": enabled}); err != nil {
		return err
	}
	nodeguard.OnNodes(ctx, nodes, func(ctx context.Context, srv *models.Server) {
		dc, err := s.clients.For(srv.ID)
		if err != nil {
			return
		}
		s.ensureLogged(ctx, srv, dc)
		if enabled {
			return
		}
		// Also covers a helper someone removed by hand, which leaves its table behind.
		if err := nodeguard.CleanUp(ctx, dc, ContainerName, nodeguard.Image(s.images), nodeguard.DropTable("inet "+Table)); err != nil {
			logger.Warn("metadata guard: could not delete the table", "node", srv.Name, "error", err)
		}
	})
	return nil
}
