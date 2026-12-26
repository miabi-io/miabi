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
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

const gib = int64(1) << 30

func testNode(id uint, edit ...func(*Node)) Node {
	n := Node{ID: id, Name: "node-" + string(rune('a'+id-1)), Online: true, Schedulable: true, NanoCPUs: 4e9, MemoryBytes: 8 * gib}
	for _, e := range edit {
		e(&n)
	}
	return n
}

func label(k, v string) func(*Node) {
	return func(n *Node) {
		if n.Labels == nil {
			n.Labels = map[string]string{}
		}
		n.Labels[k] = v
	}
}

func TestSchedulePlacement(t *testing.T) {
	reserved := func(mem int64) func(*Node) { return func(n *Node) { n.ReservedMemoryBytes = mem } }
	other := func(mem int64) func(*Node) { return func(n *Node) { n.OtherMemoryBytes = mem } }
	replicas := func(c int) func(*Node) { return func(n *Node) { n.AppReplicas = c } }
	gpus := func(c int) func(*Node) { return func(n *Node) { n.OffersGPUs, n.FreeGPUs = true, c } }
	image := func(n *Node) { n.HasImage = true }
	cordoned := func(n *Node) { n.Cordoned = true }
	unmeasured := func(n *Node) { n.NanoCPUs, n.MemoryBytes = 0, 0 }

	for name, tc := range map[string]struct {
		req   Request
		count int
		nodes []Node
		want  []uint
	}{
		"spreads over nodes":           {Request{}, 3, []Node{testNode(1), testNode(2), testNode(3)}, []uint{1, 2, 3}},
		"wraps when nodes run out":     {Request{}, 3, []Node{testNode(1), testNode(2)}, []uint{1, 2, 1}},
		"single node takes all":        {Request{MemoryBytes: gib}, 3, []Node{testNode(1)}, []uint{1, 1, 1}},
		"counts replicas in place":     {Request{}, 2, []Node{testNode(1, replicas(2)), testNode(2)}, []uint{2, 2}},
		"spreads over zones first":     {Request{}, 2, []Node{testNode(1, label(ZoneLabel, "x"), replicas(1)), testNode(2, label(ZoneLabel, "x")), testNode(3, label(ZoneLabel, "y"), reserved(6*gib))}, []uint{3, 2}},
		"prefers the emptier node":     {Request{}, 1, []Node{testNode(1, reserved(6*gib)), testNode(2, reserved(gib))}, []uint{2}},
		"other containers never block": {Request{MemoryBytes: 2 * gib}, 1, []Node{testNode(1, other(12*gib))}, []uint{1}},
		"other containers steer":       {Request{}, 1, []Node{testNode(1, other(4*gib)), testNode(2)}, []uint{2}},
		"prefers the cached image":     {Request{}, 1, []Node{testNode(1), testNode(2, image)}, []uint{2}},
		"spread beats the image":       {Request{}, 2, []Node{testNode(1), testNode(2, image)}, []uint{2, 1}},
		"leaves GPU nodes to GPU apps": {Request{}, 1, []Node{testNode(1, gpus(1)), testNode(2, reserved(4*gib))}, []uint{2}},
		"uses a GPU node when alone":   {Request{}, 1, []Node{testNode(1, gpus(1)), testNode(2, cordoned)}, []uint{1}},
		"GPU replicas take free cards": {Request{GPUs: 1}, 3, []Node{testNode(1, gpus(1)), testNode(2, gpus(2)), testNode(3)}, []uint{1, 2, 2}},
		"pinned node":                  {Request{ServerID: 2}, 2, []Node{testNode(1), testNode(2)}, []uint{2, 2}},
		"follows its volume":           {Request{Volumes: []VolumePin{{"uploads", 2}}}, 1, []Node{testNode(1), testNode(2)}, []uint{2}},
		"unmeasured node is not full":  {Request{MemoryBytes: 64 * gib}, 1, []Node{testNode(1, unmeasured)}, []uint{1}},
		"nothing to place":             {Request{}, 0, []Node{testNode(1)}, []uint{}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Schedule(tc.req, tc.count, tc.nodes)
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestScheduleSaysWhyNoNodeFits(t *testing.T) {
	for name, tc := range map[string]struct {
		req  Request
		edit func(*Node)
		want string
	}{
		"offline":       {Request{}, func(n *Node) { n.Online = false }, "node-a is offline"},
		"cordoned":      {Request{}, func(n *Node) { n.Cordoned = true }, "node-a is cordoned"},
		"unschedulable": {Request{}, func(n *Node) { n.Schedulable = false }, "node-a does not accept app replicas"},
		"pinned":        {Request{ServerID: 9}, nil, "node-a is not the node the app is pinned to"},
		"volume":        {Request{Volumes: []VolumePin{{"uploads", 9}}}, nil, `does not hold volume "uploads", which is on another location`},
		"constraint":    {Request{Constraints: []string{"node.labels.disk==ssd"}}, nil, "does not match node.labels.disk==ssd"},
		"memory":        {Request{MemoryBytes: 2 * gib}, func(n *Node) { n.ReservedMemoryBytes = 8*gib - 512<<20 }, "has 512 MiB of memory free, needs 2.0 GiB"},
		"overcommitted": {Request{MemoryBytes: gib}, func(n *Node) { n.ReservedMemoryBytes = 9 * gib }, "has 0 MiB of memory free"},
		"cpu":           {Request{NanoCPUs: 1e9}, func(n *Node) { n.ReservedNanoCPUs = 35e8 }, "has 0.5 CPU free, needs 1"},
		"gpu":           {Request{GPUs: 1}, nil, "has 0 matching GPU(s) free, needs 1"},
	} {
		t.Run(name, func(t *testing.T) {
			n := testNode(1)
			if tc.edit != nil {
				tc.edit(&n)
			}
			_, err := Schedule(tc.req, 1, []Node{n})
			var un *UnschedulableError
			if !errors.As(err, &un) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestScheduleKeepsWhatFit(t *testing.T) {
	got, err := Schedule(Request{MemoryBytes: 3 * gib}, 5, []Node{testNode(1), testNode(2)})
	if err == nil || !slices.Equal(got, []uint{1, 2, 1, 2}) {
		t.Fatalf("got %v, %v; want four placed and an error", got, err)
	}
}

func TestUnschedulableErrorStaysShort(t *testing.T) {
	nodes := make([]Node, 0, 8)
	for id := range uint(8) {
		nodes = append(nodes, testNode(id+1, func(n *Node) { n.Online = false }))
	}
	_, err := Schedule(Request{}, 1, nodes)
	if err == nil || !strings.HasSuffix(err.Error(), "node-e is offline; and 3 more") {
		t.Fatalf("err = %v", err)
	}
	if _, err := Schedule(Request{}, 1, nil); err == nil || err.Error() != "the location has no nodes" {
		t.Fatalf("err = %v", err)
	}
}

func TestScheduleIgnoresInputOrderAndLeavesItAlone(t *testing.T) {
	nodes := []Node{testNode(1), testNode(2, label(ZoneLabel, "x")), testNode(3), testNode(4, label(ZoneLabel, "x"))}
	req := Request{MemoryBytes: gib, NanoCPUs: 5e8}
	want, err := Schedule(req, 6, nodes)
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		rand.Shuffle(len(nodes), func(i, j int) { nodes[i], nodes[j] = nodes[j], nodes[i] })
		if got, _ := Schedule(req, 6, nodes); !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v for any order", got, want)
		}
	}
	for _, n := range nodes {
		if n.AppReplicas != 0 || n.ReservedMemoryBytes != 0 {
			t.Fatalf("the caller's snapshot was changed: %+v", n)
		}
	}
}

func TestConstraintsFollowSwarm(t *testing.T) {
	n := testNode(1, label("disk", "SSD"), label("miabi.pool", "web"))
	n.SwarmID, n.Hostname, n.Role, n.OS, n.Arch = "abc", "host-1", "worker", "linux", "x86_64"
	for raw, want := range map[string]bool{
		"node.labels.disk==ssd":        true,
		"node.labels.disk != ssd":      false,
		"node.labels.missing!=x":       true,
		"node.labels.missing==x":       false,
		"node.labels.miabi.pool==web":  true,
		"node.id==abc":                 true,
		"node.hostname!=host-1":        false,
		"node.role==manager":           false,
		"node.platform.os==linux":      true,
		"node.platform.arch==amd64":    true,
		"node.platform.arch!=aarch64":  true,
		"node.labels.disk==ssd==extra": false,
	} {
		if _, err := Schedule(Request{Constraints: []string{raw}}, 1, []Node{n}); (err == nil) != want {
			t.Errorf("%s: err = %v, want match %v", raw, err, want)
		}
	}
	for _, raw := range []string{"node.labels.disk=ssd", "==ssd", "node.labels.disk==", "engine.labels.x==y", "disk"} {
		_, err := Schedule(Request{Constraints: []string{raw}}, 1, []Node{n})
		var un *UnschedulableError
		if err == nil || errors.As(err, &un) {
			t.Errorf("%s: err = %v, want an invalid-constraint error", raw, err)
		}
	}
}
