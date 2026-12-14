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

package routes

import (
	"net/http"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/dto"
	"github.com/miabi-io/miabi/internal/handlers"
	"github.com/miabi-io/miabi/internal/services/cluster"
)

// Status works on plain Docker too, reporting "not enabled".
func (r *Router) clusterRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/admin/cluster").WithTagInfo(okapi.GroupTag{Name: "Cluster", Description: "The default cluster's Docker Swarm, opt-in and auto-detected."})
	admin := []okapi.Middleware{r.authenticate, r.systemAdmin}

	defs := []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        "",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.cluster.Status,
			Summary:     "Default cluster swarm status and capability",
			Response:    &dto.Response[cluster.Status]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/enable",
			Group:       g,
			Middlewares: admin,
			Handler:     okapi.H(r.h.cluster.Enable),
			Summary:     "Enable or adopt cluster mode (swarm init)",
			Request:     &handlers.EnableClusterRequest{},
			Response:    &dto.Response[cluster.Status]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/disable",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.cluster.Disable,
			Summary:     "Disable cluster mode (swarm leave)",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPatch,
			Path:        "",
			Group:       g,
			Middlewares: admin,
			Handler:     okapi.H(r.h.cluster.Rename),
			Summary:     "Rename the default cluster",
			Request:     &handlers.RenameClusterRequest{},
			Response:    &dto.Response[cluster.Status]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/control-plane-cert",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.cluster.ControlPlaneCert,
			Summary:     "The certificate the control plane serves, so agents can be pinned to it",
			Response:    &dto.Response[cluster.ControlPlaneCert]{},
		},
	}
	return append(defs, r.swarmRoutes(g, "", admin)...)
}

func (r *Router) swarmRoutes(g *okapi.Group, prefix string, admin []okapi.Middleware) []okapi.RouteDefinition {
	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        prefix + "/nodes",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.cluster.Members,
			Summary:     "List swarm nodes (managed + unmanaged members)",
			Response:    &dto.Response[[]cluster.Member]{},
		},
		{
			Method:      http.MethodGet,
			Path:        prefix + "/join-token",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.cluster.JoinToken,
			Summary:     "Manual swarm join command + worker token",
			Response:    &dto.Response[cluster.JoinInstructions]{},
		},
		{
			Method:      http.MethodPost,
			Path:        prefix + "/network/apply",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.cluster.ApplyNetworking,
			Summary:     "Convert workspace networks to cluster overlays (cross-node east-west)",
			Response:    &dto.Response[cluster.Status]{},
		},
		{
			Method:      http.MethodPost,
			Path:        prefix + "/agents",
			Group:       g,
			Middlewares: admin,
			Handler:     okapi.H(r.h.cluster.DeployAgents),
			Summary:     "Install the Miabi agent on every swarm node (global service)",
			Request:     &handlers.DeployAgentsRequest{},
			Response:    &dto.Response[cluster.AgentStatus]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        prefix + "/agents",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.cluster.RemoveAgents,
			Summary:     "Remove the cluster agent service (nodes become unmanaged)",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodGet,
			Path:        prefix + "/preflight",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.cluster.Preflight,
			Summary:     "Can this cluster's manager run multi-node Swarm, and what must be open?",
			Response:    &dto.Response[cluster.Preflight]{},
		},
		{
			Method:      http.MethodPost,
			Path:        prefix + "/net-check",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.cluster.NetCheck,
			Summary:     "Probe the overlay data plane between every pair of nodes (DNS, TCP, 1400-byte payload)",
			Response:    &dto.Response[cluster.NetCheck]{},
		},
		{
			Method:      http.MethodPost,
			Path:        prefix + "/members/{swarmNodeID}/availability",
			Group:       g,
			Middlewares: admin,
			Handler:     okapi.H(r.h.cluster.SetAvailability),
			Summary:     "Set a swarm node's scheduling availability (active | pause | drain)",
			Request:     &handlers.SetAvailabilityRequest{},
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodGet,
			Path:        prefix + "/members/{swarmNodeID}/tasks",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.cluster.NodeTasks,
			Summary:     "List the service tasks the scheduler placed on a swarm node",
			Response:    &dto.Response[[]docker.SwarmTask]{},
		},
		{
			Method:      http.MethodPost,
			Path:        prefix + "/nodes/{nodeID}/join",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.cluster.JoinNode,
			Summary:     "Join a node to the cluster",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        prefix + "/nodes/{nodeID}/leave",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.cluster.LeaveNode,
			Summary:     "Remove a node from the cluster",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}
