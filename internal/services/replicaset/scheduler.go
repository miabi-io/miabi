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

// Package replicaset places and maintains the container replicas Miabi schedules itself.
package replicaset

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// ZoneLabel has no slash because Swarm's constraint syntax, which node labels share, does not allow one.
const ZoneLabel = "miabi.zone"

// Node is a snapshot of one node at the moment of scheduling.
type Node struct {
	ID          uint
	Name        string
	SwarmID     string
	Hostname    string
	Role        string
	OS          string
	Arch        string
	Labels      map[string]string
	Online      bool
	Schedulable bool
	Cordoned    bool

	// Zero means never measured, which must not read as full.
	NanoCPUs            int64
	MemoryBytes         int64
	ReservedNanoCPUs    int64
	ReservedMemoryBytes int64
	// Limits of single containers and databases only steer the choice: nodes routinely run with their sum above capacity.
	OtherNanoCPUs    int64
	OtherMemoryBytes int64

	OffersGPUs bool
	FreeGPUs   int
	HasImage   bool
	// AppReplicas counts this app's replicas already on the node, whatever their release.
	AppReplicas int
}

type VolumePin struct {
	Volume   string
	ServerID uint
}

// Request is what one replica needs from a node.
type Request struct {
	// ServerID is the node the app is pinned to, or 0.
	ServerID    uint
	Constraints []string
	Volumes     []VolumePin
	NanoCPUs    int64
	MemoryBytes int64
	GPUs        int
}

type Refusal struct {
	Node   string
	Reason string
}

// UnschedulableError says why each node was refused; its text is shown on the pending replica.
type UnschedulableError struct{ Refusals []Refusal }

const maxRefusalsShown = 5

func (e *UnschedulableError) Error() string {
	if len(e.Refusals) == 0 {
		return "the location has no nodes"
	}
	shown := e.Refusals[:min(len(e.Refusals), maxRefusalsShown)]
	parts := make([]string, 0, len(shown)+1)
	for _, r := range shown {
		parts = append(parts, r.Node+" "+r.Reason)
	}
	if rest := len(e.Refusals) - len(shown); rest > 0 {
		parts = append(parts, fmt.Sprintf("and %d more", rest))
	}
	return "no node can run it: " + strings.Join(parts, "; ")
}

// Schedule places count replicas one after another; on error it returns the servers of those that did fit.
func Schedule(req Request, count int, nodes []Node) ([]uint, error) {
	constraints := make([]constraint, 0, len(req.Constraints))
	for _, raw := range req.Constraints {
		c, err := parseConstraint(raw)
		if err != nil {
			return nil, err
		}
		// Checked against an empty node so an unsupported attribute is reported once, not per node.
		if _, err := (&Node{}).attribute(c.key); err != nil {
			return nil, err
		}
		constraints = append(constraints, c)
	}
	nodes = slices.Clone(nodes)
	slices.SortFunc(nodes, func(a, b Node) int { return cmp.Compare(a.ID, b.ID) })

	placed := make([]uint, 0, max(count, 0))
	for range count {
		n, err := pick(req, constraints, nodes)
		if err != nil {
			return placed, err
		}
		n.ReservedNanoCPUs += req.NanoCPUs
		n.ReservedMemoryBytes += req.MemoryBytes
		n.FreeGPUs -= req.GPUs
		n.AppReplicas++
		n.HasImage = true
		placed = append(placed, n.ID)
	}
	return placed, nil
}

func pick(req Request, constraints []constraint, nodes []Node) (*Node, error) {
	zones := map[string]int{}
	for i := range nodes {
		zones[nodes[i].Labels[ZoneLabel]] += nodes[i].AppReplicas
	}
	var best *Node
	refused := &UnschedulableError{}
	for i := range nodes {
		n := &nodes[i]
		if reason := refuse(req, constraints, n, nodes); reason != nil {
			refused.Refusals = append(refused.Refusals, Refusal{Node: n.Name, Reason: reason.Error()})
			continue
		}
		// Nodes are sorted by ID and only a strictly better one wins, so equal scores always resolve the same way.
		if best == nil || compare(req, zones, n, best) < 0 {
			best = n
		}
	}
	if best == nil {
		return nil, refused
	}
	return best, nil
}

func refuse(req Request, constraints []constraint, n *Node, nodes []Node) error {
	switch {
	case !n.Online:
		return errors.New("is offline")
	case n.Cordoned:
		return errors.New("is cordoned")
	case !n.Schedulable:
		return errors.New("does not accept app replicas")
	case req.ServerID != 0 && n.ID != req.ServerID:
		return errors.New("is not the node the app is pinned to")
	}
	for _, v := range req.Volumes {
		if v.ServerID != n.ID {
			return fmt.Errorf("does not hold volume %q, which is on %s", v.Volume, nodeName(nodes, v.ServerID))
		}
	}
	for _, c := range constraints {
		ok, err := c.matches(n)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("does not match %s", c)
		}
	}
	if free := n.MemoryBytes - n.ReservedMemoryBytes; n.MemoryBytes > 0 && req.MemoryBytes > free {
		return fmt.Errorf("has %s of memory free, needs %s", formatBytes(free), formatBytes(req.MemoryBytes))
	}
	if free := n.NanoCPUs - n.ReservedNanoCPUs; n.NanoCPUs > 0 && req.NanoCPUs > free {
		return fmt.Errorf("has %s CPU free, needs %s", formatCPU(free), formatCPU(req.NanoCPUs))
	}
	if req.GPUs > max(n.FreeGPUs, 0) {
		return fmt.Errorf("has %d matching GPU(s) free, needs %d", max(n.FreeGPUs, 0), req.GPUs)
	}
	return nil
}

func compare(req Request, zones map[string]int, a, b *Node) int {
	return cmp.Or(
		cmp.Compare(zones[a.Labels[ZoneLabel]], zones[b.Labels[ZoneLabel]]),
		cmp.Compare(a.AppReplicas, b.AppReplicas),
		cmp.Compare(gpuWaste(req, a), gpuWaste(req, b)),
		cmp.Compare(a.load(), b.load()),
		cmp.Compare(imageMissing(a), imageMissing(b)),
	)
}

// Cards stay reachable for GPU apps when another node can take a GPU-free replica.
func gpuWaste(req Request, n *Node) int {
	if req.GPUs == 0 && n.OffersGPUs {
		return 1
	}
	return 0
}

func imageMissing(n *Node) int {
	if n.HasImage {
		return 0
	}
	return 1
}

// load is the committed share of the scarcer resource in tenths, so near-equal nodes tie and the cached image decides.
func (n *Node) load() int64 {
	var l int64
	if n.MemoryBytes > 0 {
		l = (n.ReservedMemoryBytes + n.OtherMemoryBytes) / max(n.MemoryBytes/10, 1)
	}
	if n.NanoCPUs > 0 {
		l = max(l, (n.ReservedNanoCPUs+n.OtherNanoCPUs)/max(n.NanoCPUs/10, 1))
	}
	return l
}

func nodeName(nodes []Node, id uint) string {
	for i := range nodes {
		if nodes[i].ID == id {
			return nodes[i].Name
		}
	}
	return "another location"
}

func formatBytes(b int64) string {
	b = max(b, 0)
	if b >= 1<<30 {
		return strconv.FormatFloat(float64(b)/(1<<30), 'f', 1, 64) + " GiB"
	}
	return strconv.FormatInt(b>>20, 10) + " MiB"
}

func formatCPU(nano int64) string {
	return strconv.FormatFloat(float64(max(nano, 0))/1e9, 'f', -1, 64)
}
