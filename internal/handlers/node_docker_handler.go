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

package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/proxy"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/edgegateway"
	"github.com/miabi-io/miabi/internal/services/eventbus"
	"github.com/miabi-io/miabi/internal/services/node"
)

// Platform-managed resources cannot be removed here; they go through their owning app or volume.

type RunContainerRequest struct {
	Body RunContainerRequestBody `json:"body"`
}

type RunContainerRequestBody struct {
	Name        string            `json:"name" required:"true"`
	Image       string            `json:"image" required:"true"`
	Env         map[string]string `json:"env"`
	Cmd         []string          `json:"cmd"`
	Ports       map[string]string `json:"ports"`  // "80/tcp" -> "8080"
	Mounts      map[string]string `json:"mounts"` // volume -> path
	MemoryBytes int64             `json:"memory_bytes"`
	NanoCPUs    int64             `json:"nano_cpus"`
	Network     string            `json:"network"`
}

type PullImageRequest struct {
	Body PullImageRequestBody `json:"body"`
}

type PullImageRequestBody struct {
	Ref string `json:"ref" required:"true"`
}

type CreateVolumeRequest struct {
	Body CreateVolumeRequestBody `json:"body"`
}

type CreateVolumeRequestBody struct {
	Name string `json:"name" required:"true"`
}

type CreateDockerNetworkRequest struct {
	Body CreateDockerNetworkRequestBody `json:"body"`
}

type CreateDockerNetworkRequestBody struct {
	Name     string `json:"name" required:"true"`
	Driver   string `json:"driver"`
	Internal bool   `json:"internal"`
}

type RunContainerResponse struct {
	ID string `json:"id"`
}

// An offline agent returns 503 so the UI can show an offline state.
func (h *NodeHandler) dc(c *okapi.Context) (docker.Client, error) {
	id, err := h.id(c)
	if err != nil {
		return nil, c.AbortBadRequest("invalid node id")
	}
	dc, err := h.manager.Clients().For(id)
	if err != nil {
		return nil, c.AbortWithError(http.StatusServiceUnavailable, err)
	}
	return dc, nil
}

func isManaged(labels map[string]string) bool {
	return docker.IsManaged(labels)
}

// An imported gateway carries no platform label, so it would otherwise slip past isManaged.
func (h *NodeHandler) isNodeGateway(nodeID uint, cont docker.Container) bool {
	if role, _ := docker.LabelValue(cont.Labels, docker.LabelRole); role == "node-gateway" {
		return true
	}
	srv, err := h.nodes.Get(nodeID)
	if err != nil {
		return false
	}
	name := edgegateway.ContainerNameFor(srv)
	for _, n := range cont.Names {
		if strings.TrimPrefix(n, "/") == name {
			return true
		}
	}
	return false
}

// With blockManaged it writes a 409 and returns true; the caller MUST then return without acting.
func (h *NodeHandler) guardContainerOp(c *okapi.Context, dc docker.Client, nodeID uint, cid string, blockManaged bool) bool {
	cont, err := dc.InspectContainer(c.Request().Context(), cid)
	if err != nil {
		return false
	}
	switch {
	case h.manager.Clients().IsSelfContainer(nodeID, cont.ID):
		_ = c.AbortWithError(http.StatusConflict, errors.New("this is the Miabi control-plane/agent container and cannot be modified from the containers list"))
	case docker.IsProtected(cont.Labels):
		// The self-check covers only this process's container; stopping miabi-postgres took the platform down.
		_ = c.AbortWithError(http.StatusConflict, errors.New(protectedMessage(cont.Labels)))
	case h.isNodeGateway(nodeID, cont):
		_ = c.AbortWithError(http.StatusConflict, errors.New("this is the node's edge gateway; manage it from the node's gateway page"))
	case blockManaged && isManaged(cont.Labels):
		_ = c.AbortWithError(http.StatusConflict, errors.New("this container is managed by Miabi; manage it from its app or gateway"))
	default:
		return false
	}
	return true
}

// Labels, not names, are the test: the operator may rename the network in the stack manifest.
func (h *NodeHandler) isPlatformInternalNetwork(ctx context.Context, dc docker.Client, ref string) bool {
	nets, err := dc.ListNetworks(ctx)
	if err != nil {
		return false
	}
	for _, n := range nets {
		if !docker.NetworkRefMatches(n, ref) {
			continue
		}
		return docker.IsPlatformNetwork(n.Labels)
	}
	return false
}

func protectedMessage(labels map[string]string) string {
	role, _ := docker.LabelValue(labels, docker.LabelRole)
	what := map[string]string{
		docker.RoleControlPlane:  "the Miabi control plane",
		docker.RolePlatformDB:    "Miabi's own database",
		docker.RolePlatformCache: "Miabi's own Redis",
		docker.RoleGateway:       "the Miabi gateway",
		docker.RoleAgent:         "this node's Miabi agent",
		docker.RoleRegistry:      "the built-in registry",
	}[role]
	if what == "" {
		what = "part of the Miabi platform"
	}
	msg := "this container is " + what + " and cannot be stopped or removed from the containers list"
	if docker.ManagedBy(labels) == docker.ManagedByCompose {
		msg += "; it is managed by Docker Compose (docker compose up -d in your Miabi install directory)"
	}
	return msg
}

type NodeContainersListRequest struct {
	All bool `query:"all" default:"true" description:"Include stopped containers; false lists running ones only"`
}

func (h *NodeHandler) ContainersList(c *okapi.Context, req *NodeContainersListRequest) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	list, err := dc.ListContainers(c.Request().Context(), req.All)
	if err != nil {
		return c.AbortInternalServerError("failed to list containers", err)
	}
	return ok(c, list)
}

// Keeps a platform admin from reading another workspace's container logs.
func foreignWorkspaceContainer(labels map[string]string, member map[uint]bool) bool {
	if docker.IsPlatformInfra(labels) {
		return false
	}
	wsID, ok := docker.WorkspaceID(labels)
	if !ok {
		return false // not workspace-owned
	}
	return !member[wsID]
}

// A failed inspect is ignored so the stream surfaces its own 404.
func (h *NodeHandler) blockForeignLogs(c *okapi.Context, dc docker.Client, cid string) bool {
	if h.members == nil {
		return false
	}
	cont, err := dc.InspectContainer(c.Request().Context(), cid)
	if err != nil {
		return false
	}
	if !foreignWorkspaceContainer(cont.Labels, h.memberWorkspaces(c)) {
		return false
	}
	_ = c.AbortForbidden("these logs belong to another workspace's container; you are not a member of that workspace")
	return true
}

func (h *NodeHandler) memberWorkspaces(c *okapi.Context) map[uint]bool {
	member := map[uint]bool{}
	rows, err := h.members.ListForUser(middlewares.UserID(c))
	if err != nil {
		return member
	}
	for _, r := range rows {
		member[r.ID] = true
	}
	return member
}

// Built from live Docker so it includes containers deployed outside Miabi.
type NodePortUsage struct {
	HostPort    int    `json:"host_port"`
	PrivatePort int    `json:"private_port"`
	Protocol    string `json:"protocol"`
	Container   string `json:"container"`
	ContainerID string `json:"container_id"`
	Managed     bool   `json:"managed"` // owned by Miabi (miabi.* label)
}

func (h *NodeHandler) NodePorts(c *okapi.Context) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	list, err := dc.ListContainers(c.Request().Context(), false) // running only
	if err != nil {
		return c.AbortInternalServerError("failed to list containers", err)
	}
	out := []NodePortUsage{}
	for _, ct := range list {
		name := ct.ID
		if len(ct.Names) > 0 {
			name = strings.TrimPrefix(ct.Names[0], "/")
		}
		managed := isManaged(ct.Labels)
		for _, p := range ct.Ports {
			if p.PublicPort == 0 {
				continue // not published to the host
			}
			out = append(out, NodePortUsage{
				HostPort: int(p.PublicPort), PrivatePort: int(p.PrivatePort), Protocol: p.Protocol,
				Container: name, ContainerID: ct.ID, Managed: managed,
			})
		}
	}
	return ok(c, out)
}

// ContainerStat is one container's live resource sample.
type ContainerStat struct {
	ID string `json:"id"`
	docker.StatsSample
}

// The UI derives net rate from successive samples.
func (h *NodeHandler) ContainersStats(c *okapi.Context) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	ctx := c.Request().Context()
	list, err := dc.ListContainers(ctx, false) // running only
	if err != nil {
		return c.AbortInternalServerError("failed to list containers", err)
	}
	out := make([]ContainerStat, len(list))
	sem := make(chan struct{}, 8) // bound concurrent stats calls
	var wg sync.WaitGroup
	for i := range list {
		out[i].ID = list[i].ID
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, cid string) {
			defer wg.Done()
			defer func() { <-sem }()
			sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if s, serr := dc.StatsOnce(sctx, cid); serr == nil {
				out[i].StatsSample = s
			}
		}(i, list[i].ID)
	}
	wg.Wait()
	return ok(c, out)
}

func (h *NodeHandler) InspectContainer(c *okapi.Context) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	cont, err := dc.InspectContainer(c.Request().Context(), c.Param("cid"))
	if err != nil {
		return h.dockerErr(c, err, "container")
	}
	return ok(c, cont)
}

func (h *NodeHandler) RunContainer(c *okapi.Context, req *RunContainerRequest) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	env := make([]string, 0, len(req.Body.Env))
	for k, v := range req.Body.Env {
		env = append(env, k+"="+v)
	}
	networks := []string{node.AppNetwork}
	if req.Body.Network != "" {
		// An admin could type the platform network name, and a container on it can dial Postgres and Redis.
		if h.isPlatformInternalNetwork(c.Request().Context(), dc, req.Body.Network) {
			return c.AbortWithError(http.StatusConflict, fmt.Errorf(
				"%q is the platform's private network — the control plane, its database and its cache live "+
					"there and nothing else may join them", req.Body.Network))
		}
		networks = []string{req.Body.Network}
	}
	id, err := dc.RunContainer(c.Request().Context(), docker.RunSpec{
		Name: req.Body.Name, Image: req.Body.Image, Env: env, Cmd: req.Body.Cmd,
		Ports: req.Body.Ports, Mounts: req.Body.Mounts, Networks: networks,
		MemoryBytes: req.Body.MemoryBytes, NanoCPUs: req.Body.NanoCPUs,
	})
	if err != nil {
		return c.AbortInternalServerError("failed to run container", err)
	}
	h.recordDocker(c, "container.run", "container", id)
	return created(c, RunContainerResponse{ID: id})
}

func (h *NodeHandler) StopContainer(c *okapi.Context) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	id, _ := h.id(c)
	if h.guardContainerOp(c, dc, id, c.Param("cid"), h.secEnforce) {
		return nil // 409 already written by the guard
	}
	if err := dc.StopContainer(c.Request().Context(), c.Param("cid"), 10); err != nil {
		return h.dockerErr(c, err, "container")
	}
	h.recordDocker(c, "container.stop", "container", c.Param("cid"))
	return message(c, "container stopped")
}

func (h *NodeHandler) RestartContainer(c *okapi.Context) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	id, _ := h.id(c)
	if h.guardContainerOp(c, dc, id, c.Param("cid"), false) {
		return nil // 409 already written by the guard
	}
	if err := dc.RestartContainer(c.Request().Context(), c.Param("cid"), 10); err != nil {
		return h.dockerErr(c, err, "container")
	}
	h.recordDocker(c, "container.restart", "container", c.Param("cid"))
	return message(c, "container restarted")
}

type NodeRemoveContainerRequest struct {
	Force bool `query:"force" description:"Kill and remove the container even if it is running"`
}

func (h *NodeHandler) RemoveContainer(c *okapi.Context, req *NodeRemoveContainerRequest) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	cid := c.Param("cid")
	id, _ := h.id(c)
	// Disabling security enforcement is a break-glass escape hatch.
	if h.guardContainerOp(c, dc, id, cid, h.secEnforce) {
		return nil // 409 already written by the guard
	}
	if err := dc.RemoveContainer(c.Request().Context(), cid, req.Force); err != nil {
		return h.dockerErr(c, err, "container")
	}
	h.recordDocker(c, "container.remove", "container", cid)
	return message(c, "container removed")
}

type NodeLogsRequest struct {
	Follow bool   `query:"follow" description:"Keep the stream open for new lines"`
	Tail   string `query:"tail" default:"100" description:"Lines of history to send first: a number (capped at 5000) or all; invalid values fall back to 100"`
}

// Another tenant's logs can leak secrets; unowned and infra containers are exempt.
func (h *NodeHandler) ContainerLogs(c *okapi.Context, req *NodeLogsRequest) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	if h.blockForeignLogs(c, dc, c.Param("cid")) {
		return nil // 403 already written by the guard
	}
	serr := dc.StreamLogs(c.Request().Context(), c.Param("cid"), req.Follow, req.Tail, func(line docker.LogLine) error {
		return c.SSESendJSON(line)
	})
	if errors.Is(serr, docker.ErrNotFound) {
		return c.AbortNotFound("container not found")
	}
	return serr
}

// ContainerStats streams resource usage samples as Server-Sent Events.
func (h *NodeHandler) ContainerStats(c *okapi.Context) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	serr := dc.StreamStats(c.Request().Context(), c.Param("cid"), func(s docker.StatsSample) error {
		return c.SSESendJSON(s)
	})
	if errors.Is(serr, docker.ErrNotFound) {
		return c.AbortNotFound("container not found")
	}
	return serr
}

func (h *NodeHandler) PullImage(c *okapi.Context, req *PullImageRequest) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	if perr := dc.PullImage(c.Request().Context(), req.Body.Ref, nil); perr != nil {
		return c.AbortInternalServerError("failed to pull image", perr)
	}
	h.recordDocker(c, "image.pull", "image", req.Body.Ref)
	return message(c, "image pulled")
}

func (h *NodeHandler) NetworksList(c *okapi.Context) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	nets, err := dc.ListNetworks(c.Request().Context())
	if err != nil {
		return c.AbortInternalServerError("failed to list networks", err)
	}
	return ok(c, nets)
}

func (h *NodeHandler) CreateNetwork(c *okapi.Context, req *CreateDockerNetworkRequest) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	if _, cerr := dc.CreateNetwork(c.Request().Context(), req.Body.Name, req.Body.Driver, req.Body.Internal); cerr != nil {
		return c.AbortInternalServerError("failed to create network", cerr)
	}
	h.recordDocker(c, "network.create", "network", req.Body.Name)
	return message(c, "network created")
}

func (h *NodeHandler) RemoveNetwork(c *okapi.Context) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	name := c.Param("name")
	if nets, lerr := dc.ListNetworks(c.Request().Context()); lerr == nil {
		for _, n := range nets {
			if (n.Name == name || n.ID == name) && isManaged(n.Labels) {
				return c.AbortWithError(http.StatusConflict, errors.New("this network is managed by Miabi"))
			}
		}
	}
	if err := dc.RemoveNetwork(c.Request().Context(), name); err != nil {
		return h.dockerErr(c, err, "network")
	}
	h.recordDocker(c, "network.remove", "network", name)
	return message(c, "network removed")
}

func (h *NodeHandler) VolumesList(c *okapi.Context) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	vols, err := dc.ListVolumes(c.Request().Context())
	if err != nil {
		return c.AbortInternalServerError("failed to list volumes", err)
	}
	return ok(c, vols)
}

func (h *NodeHandler) CreateVolume(c *okapi.Context, req *CreateVolumeRequest) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	vol, cerr := dc.CreateVolume(c.Request().Context(), req.Body.Name, nil, 0)
	if cerr != nil {
		return c.AbortInternalServerError("failed to create volume", cerr)
	}
	h.recordDocker(c, "volume.create", "volume", vol.Name)
	return created(c, vol)
}

type NodeRemoveVolumeRequest struct {
	Force bool `query:"force" description:"Remove the volume even if a container still references it"`
}

func (h *NodeHandler) RemoveVolume(c *okapi.Context, req *NodeRemoveVolumeRequest) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	name := c.Param("name")
	// Guard: managed volumes (app data) are removed via their volume page.
	if v, ierr := dc.InspectVolume(c.Request().Context(), name); ierr == nil && isManaged(v.Labels) {
		return c.AbortWithError(http.StatusConflict, errors.New("this volume is managed by Miabi; remove it from its volume page"))
	}
	if err := dc.RemoveVolume(c.Request().Context(), name, req.Force); err != nil {
		return h.dockerErr(c, err, "volume")
	}
	h.recordDocker(c, "volume.remove", "volume", name)
	return message(c, "volume removed")
}

// GatewayStatus reports the live state of the node's gateway container.
type GatewayStatus struct {
	Connectivity   string `json:"connectivity"`
	Deployed       bool   `json:"deployed"` // container exists
	Running        bool   `json:"running"`
	Imported       bool   `json:"imported"`            // adopted from a pre-existing container
	Container      string `json:"container,omitempty"` // the tracked container name
	Image          string `json:"image,omitempty"`     // running container's image
	ImageEffective string `json:"image_effective,omitempty"`
	ImageOverride  string `json:"image_override,omitempty"`
	Health         string `json:"health,omitempty"`
	Status         string `json:"status,omitempty"`
	// RedisShared means it reuses the platform Redis rather than a per-node one.
	RedisEnabled bool `json:"redis_enabled"`
	RedisShared  bool `json:"redis_shared"`
	// "shared" is the central passphrase, which an imported gateway also falls back to since Miabi never redeploys it.
	ConfigEncrypted bool   `json:"config_encrypted"`
	ConfigKeyScope  string `json:"config_key_scope,omitempty"` // node | cluster | shared
	// ProviderCluster is the cluster whose endpoint the gateway polls; empty means its own node endpoint.
	ProviderCluster string `json:"provider_cluster,omitempty"`
	// LegacyProviderCluster is set when a customised config still polls the node endpoint for a node serving that cluster.
	LegacyProviderCluster string `json:"legacy_provider_cluster,omitempty"`
	// Update is the in-flight safe-update progress, if any.
	Update *models.GatewayUpdateProgress `json:"update,omitempty"`
}

type GatewayUpdateEvent struct {
	Update *models.GatewayUpdateProgress `json:"update,omitempty"`
}

func gwTopic(nodeID uint) string { return fmt.Sprintf("node-gateway:%d", nodeID) }

func gatewayUpdateActive(p *models.GatewayUpdateProgress) bool {
	return p != nil && p.Phase != "" && p.Phase != "done" && p.Phase != "failed"
}

func (h *NodeHandler) gatewayRedisPassword(srv *models.Server) string {
	if srv.IsLocal {
		return ""
	}
	pw, err := h.nodes.GatewayRedisPassword(srv.ID)
	if err != nil {
		return ""
	}
	return pw
}

// GatewayState returns the node's gateway connectivity + live container status.
func (h *NodeHandler) GatewayState(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid node id")
	}
	srv, err := h.nodes.Get(id)
	if err != nil {
		return c.AbortNotFound("node not found")
	}
	out := GatewayStatus{
		Connectivity:   string(srv.Connectivity),
		Imported:       srv.GatewayImported,
		Container:      edgegateway.ContainerNameFor(srv),
		ImageEffective: h.gateway.Image(srv),
		ImageOverride:  srv.GatewayImage,
		RedisEnabled:   h.gateway.RedisEnabled(srv),
		RedisShared:    srv.IsLocal,
		Update:         srv.GatewayUpdate,
	}
	out.ProviderCluster = h.gateway.ProviderScope(srv)
	out.LegacyProviderCluster = h.gateway.LegacyProviderCluster(srv)
	if key := h.gateway.EffectiveConfigKey(srv, proxy.CentralConfigKey()); key != "" {
		out.ConfigEncrypted = true
		switch {
		case key == proxy.CentralConfigKey():
			out.ConfigKeyScope = "shared"
		case out.ProviderCluster != "":
			out.ConfigKeyScope = "cluster"
		default:
			out.ConfigKeyScope = "node"
		}
	}
	dc, derr := h.manager.Clients().For(id)
	if derr != nil {
		return ok(c, out) // offline: connectivity known, no live status
	}
	if cont, ierr := dc.InspectContainer(c.Request().Context(), out.Container); ierr == nil {
		out.Deployed = true
		out.Running = cont.State == "running"
		out.Image = cont.Image
		out.Health = cont.Health
		out.Status = cont.Status
	}
	return ok(c, out)
}

func (h *NodeHandler) GatewayDeploy(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid node id")
	}
	srv, err := h.nodes.Get(id)
	if err != nil {
		return c.AbortNotFound("node not found")
	}
	if srv.Connectivity != models.ConnectivityEdgeGateway {
		return c.AbortBadRequest("node connectivity is not edge-gateway")
	}
	dc, err := h.manager.Clients().For(id)
	if err != nil {
		return c.AbortWithError(http.StatusServiceUnavailable, err)
	}
	tok, err := h.nodes.GatewayToken(id)
	if err != nil {
		return c.AbortInternalServerError("failed to mint gateway token", err)
	}
	if err := h.gateway.Ensure(c.Request().Context(), dc, srv, tok, h.gatewayRedisPassword(srv)); err != nil {
		return c.AbortInternalServerError("failed to deploy gateway", err)
	}
	h.nodes.MarkGatewayDeployed(id)
	h.record(c, "node.gateway_deploy", id)
	return message(c, "gateway deployed")
}

// A test container with the same config is observed for a grace window, then promoted.
func (h *NodeHandler) GatewayUpdate(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid node id")
	}
	srv, err := h.nodes.Get(id)
	if err != nil {
		return c.AbortNotFound("node not found")
	}
	if srv.Connectivity != models.ConnectivityEdgeGateway {
		return c.AbortBadRequest("node connectivity is not edge-gateway")
	}
	if srv.GatewayImported {
		return c.AbortBadRequest("this gateway was imported and is managed externally; use Install/redeploy to convert it to a managed gateway")
	}
	if gatewayUpdateActive(srv.GatewayUpdate) {
		return c.AbortWithError(http.StatusConflict, errors.New("a gateway update is already in progress"))
	}
	dc, err := h.manager.Clients().For(id)
	if err != nil {
		return c.AbortWithError(http.StatusServiceUnavailable, err)
	}
	tok, err := h.nodes.GatewayToken(id)
	if err != nil {
		return c.AbortInternalServerError("failed to mint gateway token", err)
	}

	to := h.gateway.Image(srv)
	from := ""
	if cont, ierr := dc.InspectContainer(c.Request().Context(), edgegateway.ContainerNameFor(srv)); ierr == nil {
		from = cont.Image
	}
	prog := &models.GatewayUpdateProgress{FromImage: from, ToImage: to, Phase: "queued"}
	_ = h.nodes.SetGatewayUpdate(id, prog)
	h.publishGatewayUpdate(id, prog)

	go h.runGatewayUpdate(id, dc, srv, tok, h.gatewayRedisPassword(srv), from, to)
	h.record(c, "node.gateway_update", id)
	return ok(c, prog)
}

// The request context is gone by now, so it uses a fresh bounded context.
func (h *NodeHandler) runGatewayUpdate(id uint, dc docker.Client, srv *models.Server, token, redisPassword, from, to string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	onPhase := func(phase string, cause error) {
		p := &models.GatewayUpdateProgress{FromImage: from, ToImage: to, Phase: phase}
		if cause != nil {
			p.Error = cause.Error()
		}
		_ = h.nodes.SetGatewayUpdate(id, p)
		h.publishGatewayUpdate(id, p)
	}
	if err := h.gateway.SafeUpdate(ctx, dc, srv, token, redisPassword, onPhase); err != nil {
		return // failure already persisted + published by onPhase
	}
	h.nodes.MarkGatewayDeployed(id)
	_ = h.nodes.SetGatewayUpdate(id, nil)
}

// GatewayEvents streams a node gateway's safe-update progress as SSE.
func (h *NodeHandler) GatewayEvents(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid node id")
	}
	srv, err := h.nodes.Get(id)
	if err != nil {
		return c.AbortNotFound("node not found")
	}
	// Initial snapshot so a late subscriber sees the current phase immediately.
	if err := c.SSESendJSON(eventbus.Event{Type: "status", Data: GatewayUpdateEvent{Update: srv.GatewayUpdate}}); err != nil {
		return err
	}
	if h.bus == nil {
		<-c.Request().Context().Done()
		return nil
	}
	ch, unsubscribe := h.bus.Subscribe(gwTopic(id))
	defer unsubscribe()
	for {
		select {
		case <-c.Request().Context().Done():
			return nil
		case e, ok := <-ch:
			if !ok {
				return nil
			}
			if err := c.SSESendJSON(e); err != nil {
				return err
			}
		}
	}
}

func (h *NodeHandler) publishGatewayUpdate(id uint, p *models.GatewayUpdateProgress) {
	if h.bus == nil {
		return
	}
	h.bus.Publish(gwTopic(id), eventbus.Event{Type: "status", Data: GatewayUpdateEvent{Update: p}})
}

// For an imported gateway it only stops tracking; the admin's own container keeps running.
func (h *NodeHandler) GatewayTeardown(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid node id")
	}
	srv, err := h.nodes.Get(id)
	if err != nil {
		return c.AbortNotFound("node not found")
	}
	if srv.GatewayImported {
		if _, rerr := h.nodes.ReleaseGateway(id); rerr != nil {
			return c.AbortInternalServerError("failed to release gateway", rerr)
		}
		h.record(c, "node.gateway_release", id)
		return message(c, "stopped managing the imported gateway (container left running)")
	}
	dc, err := h.manager.Clients().For(id)
	if err != nil {
		return c.AbortWithError(http.StatusServiceUnavailable, err)
	}
	h.gateway.Teardown(c.Request().Context(), dc)
	h.record(c, "node.gateway_teardown", id)
	return message(c, "gateway removed")
}

type NodeGatewayCandidate struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Image string `json:"image"`
	State string `json:"state"`
}

func (h *NodeHandler) GatewayCandidates(c *okapi.Context) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	list, err := dc.ListContainers(c.Request().Context(), true)
	if err != nil {
		return c.AbortInternalServerError("failed to list containers", err)
	}
	out := []NodeGatewayCandidate{}
	for _, ct := range list {
		if !edgegateway.LooksLikeGateway(ct.Image) {
			continue
		}
		name := ct.ID
		if len(ct.Names) > 0 {
			name = strings.TrimPrefix(ct.Names[0], "/")
		}
		out = append(out, NodeGatewayCandidate{ID: ct.ID, Name: name, Image: ct.Image, State: ct.State})
	}
	return ok(c, out)
}

// ImportGatewayRequest selects an existing gateway container to adopt.
type ImportGatewayRequest struct {
	Body ImportGatewayRequestBody `json:"body"`
}

type ImportGatewayRequestBody struct {
	// If empty and exactly one candidate exists on the node, that one is adopted.
	Container string `json:"container"`
}

// No recreate, zero downtime.
func (h *NodeHandler) GatewayImport(c *okapi.Context, req *ImportGatewayRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid node id")
	}
	dc, err := h.manager.Clients().For(id)
	if err != nil {
		return c.AbortWithError(http.StatusServiceUnavailable, err)
	}
	ctx := c.Request().Context()
	target := strings.TrimSpace(req.Body.Container)
	if target == "" {
		// Auto-pick when there is exactly one gateway-looking container.
		list, lerr := dc.ListContainers(ctx, true)
		if lerr != nil {
			return c.AbortInternalServerError("failed to list containers", lerr)
		}
		var matches []docker.Container
		for _, ct := range list {
			if edgegateway.LooksLikeGateway(ct.Image) {
				matches = append(matches, ct)
			}
		}
		if len(matches) == 0 {
			return c.AbortBadRequest("no gateway-like container found to import; install one instead")
		}
		if len(matches) > 1 {
			return c.AbortBadRequest("multiple gateway containers found; specify which to import")
		}
		target = matches[0].ID
	}
	cfg, err := dc.InspectContainerConfig(ctx, target)
	if err != nil {
		return h.dockerErr(c, err, "container")
	}
	name := strings.TrimPrefix(target, "/")
	if cfg.Name != "" {
		name = strings.TrimPrefix(cfg.Name, "/")
	}
	// Best-effort: a read failure falls back to the rendered default config.
	configPath := edgegateway.ConfigFilePath(cfg.Entrypoint, cfg.Command, cfg.Env)
	var configYAML string
	if data, rerr := dc.ReadContainerFile(ctx, target, configPath); rerr == nil {
		configYAML = string(data)
	}
	if _, err := h.nodes.AdoptGateway(id, name, cfg.Image, configYAML); err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, "node.gateway_import", id)
	return h.GatewayState(c)
}

type NodeGatewayConfigResponse struct {
	Config                string `json:"config"`
	Default               string `json:"default"`
	IsDefault             bool   `json:"is_default"`
	LegacyProviderCluster string `json:"legacy_provider_cluster"`
}

func (h *NodeHandler) GatewayConfig(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid node id")
	}
	srv, err := h.nodes.Get(id)
	if err != nil {
		return c.AbortNotFound("node not found")
	}
	def := h.gateway.RenderConfig(srv)
	cfg := srv.GatewayConfigYAML
	isDefault := strings.TrimSpace(cfg) == ""
	if isDefault {
		cfg = def
	}
	return ok(c, NodeGatewayConfigResponse{Config: cfg, Default: def, IsDefault: isDefault, LegacyProviderCluster: h.gateway.LegacyProviderCluster(srv)})
}

// UpdateNodeGatewayConfigRequest is the body for saving a node's gateway config.
type UpdateNodeGatewayConfigRequest struct {
	Body UpdateNodeGatewayConfigRequestBody `json:"body"`
}

type UpdateNodeGatewayConfigRequestBody struct {
	// Config is the goma.yml; empty resets the node to the rendered default.
	Config string `json:"config"`
}

func (h *NodeHandler) UpdateGatewayConfig(c *okapi.Context, req *UpdateNodeGatewayConfigRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid node id")
	}
	config := req.Body.Config
	if strings.TrimSpace(config) != "" {
		if verr := edgegateway.Validate(config); verr != nil {
			return c.AbortBadRequest(verr.Error())
		}
	}
	if _, err := h.nodes.SetGatewayConfig(id, config); err != nil {
		return c.AbortNotFound("node not found")
	}
	h.record(c, "node.gateway_config_update", id)
	return h.GatewayConfig(c)
}

// UpdateNodeGatewayImageRequest is the body for overriding a node's gateway image.
type UpdateNodeGatewayImageRequest struct {
	Body UpdateNodeGatewayImageRequestBody `json:"body"`
}

type UpdateNodeGatewayImageRequestBody struct {
	// Image is the gateway image/tag; empty resets to the resolved default.
	Image string `json:"image"`
}

func (h *NodeHandler) UpdateGatewayImage(c *okapi.Context, req *UpdateNodeGatewayImageRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid node id")
	}
	if _, err := h.nodes.SetGatewayImage(id, req.Body.Image); err != nil {
		return c.AbortNotFound("node not found")
	}
	h.record(c, "node.gateway_image_update", id)
	return h.GatewayState(c)
}

// GatewayLogs streams the node gateway container's logs as SSE.
func (h *NodeHandler) GatewayLogs(c *okapi.Context, req *NodeLogsRequest) error {
	dc, err := h.dc(c)
	if err != nil {
		return err
	}
	name := edgegateway.ContainerName
	if id, ierr := h.id(c); ierr == nil {
		if srv, gerr := h.nodes.Get(id); gerr == nil {
			name = edgegateway.ContainerNameFor(srv)
		}
	}
	serr := dc.StreamLogs(c.Request().Context(), name, req.Follow, req.Tail, func(line docker.LogLine) error {
		return c.SSESendJSON(line)
	})
	if errors.Is(serr, docker.ErrNotFound) {
		return c.AbortNotFound("gateway not deployed")
	}
	return serr
}

func (h *NodeHandler) recordDocker(c *okapi.Context, action, targetType, targetID string) {
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{ActorID: &actor, Action: action, TargetType: targetType, TargetID: targetID, IP: c.RealIP()})
}

func (h *NodeHandler) dockerErr(c *okapi.Context, err error, kind string) error {
	if errors.Is(err, docker.ErrNotFound) {
		return c.AbortNotFound(kind + " not found")
	}
	return c.AbortInternalServerError("docker operation failed", err)
}
