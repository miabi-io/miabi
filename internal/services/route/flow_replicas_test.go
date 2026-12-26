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

package route

import (
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

func replicatedFixture() flowInput {
	in := flowFixture()
	in.app.Replicas = 3
	in.app.ReplicaAliases = []string{"a-r1", "a-r3"}
	in.health = func(rel *models.Release) *models.ReleaseHealth {
		if rel.ID == 2 {
			return &models.ReleaseHealth{Status: "running", Running: 1, Desired: 1, Replicas: []models.ReleaseReplica{
				{Number: 1, Node: "n1", State: "running", Alias: "a-r4-canary"}}}
		}
		return &models.ReleaseHealth{Status: "starting", Running: 2, Desired: 3, Replicas: []models.ReleaseReplica{
			{Number: 1, Node: "n1", State: "running", Alias: "a-r1"},
			{Number: 2, State: "pending", Message: "no node can run it"},
			{Number: 3, Node: "n3", State: "running", Alias: "a-r3"}}}
	}
	return in
}

func TestFlowGroupsReplicasIntoOneBackend(t *testing.T) {
	f := buildFlow(replicatedFixture())
	if len(f.Backends) != 1 {
		t.Fatalf("%d backends, want one for the release", len(f.Backends))
	}
	b := f.Backends[0]
	if b.Weight != 100 || b.Endpoint != "" || b.Balancer != BalancerGateway || len(b.Replicas) != 3 {
		t.Fatalf("backend = %+v", b)
	}
	if !b.Replicas[0].Serving || b.Replicas[0].Endpoint != "http://a-r1:8080" || b.Replicas[1].Serving || !b.Replicas[2].Serving {
		t.Errorf("replicas = %+v, want only the placed ones serving", b.Replicas)
	}
}

func TestFlowCanaryWeightIsAShareNotAGatewayWeight(t *testing.T) {
	in := replicatedFixture()
	in.app.CanaryReleaseID, in.app.CanaryWeight = uintp(2), 20
	in.app.CanaryReplicaAliases = []string{"a-r4-canary"}
	f := buildFlow(in)
	if len(f.Backends) != 2 || f.Backends[0].Weight != 80 || f.Backends[1].Weight != 20 {
		t.Fatalf("backends = %+v, want 80 and 20 percent", f.Backends)
	}
	if c := f.Backends[1]; c.Role != "canary" || len(c.Replicas) != 1 || !c.Replicas[0].Serving {
		t.Errorf("canary = %+v", c)
	}
	tr := buildTrace(f, in.app, nil, TraceRequest{Method: "GET", Scheme: "https", Host: "api.example.com", Path: "/api"})
	if tr.Result.CanaryChance != 20 {
		t.Errorf("trace gives the canary %d%%, want 20", tr.Result.CanaryChance)
	}
	last := tr.Steps[len(tr.Steps)-1]
	if last.Code != "forwarded_replicas" || last.Params["count"] != "2" {
		t.Errorf("last step = %+v, want it forwarded to one of the 2 serving replicas", last)
	}
}

func TestFlowServiceKeepsItsNameAndListsItsTasks(t *testing.T) {
	in := flowFixture()
	in.app.RuntimeKind = models.RuntimeService
	in.health = func(*models.Release) *models.ReleaseHealth {
		return &models.ReleaseHealth{Status: "running", Running: 2, Desired: 2, Replicas: []models.ReleaseReplica{
			{Number: 1, Node: "n1", State: "running", Serving: true}, {Number: 2, Node: "n2", State: "running", Serving: true}}}
	}
	b := buildFlow(in).Backends[0]
	if b.Balancer != BalancerSwarm || b.Endpoint == "" || len(b.Replicas) != 2 || b.Replicas[0].Endpoint != "" {
		t.Errorf("backend = %+v", b)
	}
}
