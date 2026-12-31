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
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/edgegateway"
	"github.com/miabi-io/miabi/internal/services/node"
	"github.com/miabi-io/miabi/internal/services/nodeguard"
)

// State is what the helper last reported.
type State string

const (
	StateOff     State = "off"
	StateApplied State = "applied"
	// StateWaiting has never found a gateway, so nothing is filtered yet.
	StateWaiting State = "waiting"
	// StateOpen stopped filtering because the running gateway's port could not be found.
	StateOpen        State = "open"
	StateFailed      State = "failed"
	StateUnsupported State = "unsupported"
	// StateUnknown means the node or its helper did not answer.
	StateUnknown State = "unknown"
)

// The helper checks at least once a minute; older than this and it is stuck.
const staleAfter = 3 * time.Minute

// Status is a node's isolation as an admin sees it.
type Status struct {
	Enabled bool `json:"enabled"`
	// ClusterEnabled means the node follows its cluster and cannot be turned off alone.
	ClusterEnabled bool   `json:"cluster_enabled"`
	State          State  `json:"state"`
	Reason         string `json:"reason,omitempty"`
	// Dropped counts packets dropped since the rules were last loaded.
	Dropped   int64      `json:"dropped"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	Blockers  []Blocker  `json:"blockers"`
}

// Blocker is a workload that must change before isolation can be turned on.
type Blocker struct {
	Kind        string `json:"kind"`
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	WorkspaceID uint   `json:"workspace_id"`
	Workspace   string `json:"workspace"`
	Reason      string `json:"reason"`
}

// ErrNodeNotFound is returned for an unknown node.
var ErrNodeNotFound = errors.New("node not found")

// BlockedError refuses to turn isolation on while workloads would break or could get around it.
type BlockedError struct{ Blockers []Blocker }

func (e *BlockedError) Error() string {
	return "tenant isolation cannot be turned on until these workloads are changed: " + blockerNames(e.Blockers)
}

func blockerNames(blockers []Blocker) string {
	names := make([]string, len(blockers))
	for i, b := range blockers {
		names[i] = b.Workspace + "/" + b.Name
	}
	return strings.Join(names, ", ")
}

func (e *BlockedError) Code() string { return "PROXY_ISOLATION_BLOCKED" }

type servers interface {
	List() ([]models.Server, error)
	FindByID(id uint) (*models.Server, error)
	SetProxyIsolation(id uint, enabled bool) error
}

type grantedApps interface {
	ListWithGrants() ([]models.Application, error)
}

type routeCounter interface {
	CountByApp(appID uint) (int64, error)
}

type databases interface {
	ListAllInstances() ([]models.DatabaseInstance, error)
}

// Deps are the stores the service reads.
type Deps struct {
	Clients    nodeguard.NodeDocker
	Servers    servers
	Clusters   clusters
	Apps       grantedApps
	Routes     routeCounter
	Databases  databases
	Workspaces workspaceFinder
}

// Service turns tenant isolation on and off per node and keeps the helper in place.
type Service struct {
	d      Deps
	images nodeguard.ImageResolver
}

func NewService(d Deps) *Service { return &Service{d: d} }

// SetImageResolver wires the deployment-config resolver for the helper image.
func (s *Service) SetImageResolver(r nodeguard.ImageResolver) { s.images = r }

func (s *Service) spec(srv *models.Server, gateway bool, engine string) docker.RunSpec {
	gateways := []string{edgegateway.CentralContainerName}
	if srv.GatewayContainer != "" && srv.GatewayContainer != edgegateway.CentralContainerName {
		gateways = append(gateways, srv.GatewayContainer)
	}
	expectGateway := "0"
	if gateway {
		expectGateway = "1"
	}
	return nodeguard.Helper{
		Name:   ContainerName,
		Role:   docker.RoleProxyGuard,
		Image:  nodeguard.Image(s.images),
		Script: guardScript,
		Env: []string{
			"MB_ENGINE=" + engine,
			"MB_NETWORK=" + node.AppNetwork,
			"MB_OVERLAY=" + node.IngressOverlay,
			"MB_GATEWAY=" + expectGateway,
			"MB_IMAGE=" + nodeguard.Image(s.images),
			"MB_INSPECT=" + inspectFormat(gateways),
			"MB_NFT_RULES=" + base64.StdEncoding.EncodeToString([]byte(Ruleset())),
			"MB_OVERLAY_RULES=" + base64.StdEncoding.EncodeToString([]byte(OverlayRuleset())),
		},
		CapAdd: guardCaps,
		// Two Docker CLI processes at once were measured at 50 MB.
		MemoryBytes: 128 << 20,
	}.Spec()
}

// Entering another network namespace takes SYS_ADMIN, and finding a container's takes SYS_PTRACE.
var guardCaps = []string{"SYS_ADMIN", "SYS_PTRACE"}

// Ensure makes the node's helper match its switch; cheap when nothing changed.
func (s *Service) Ensure(ctx context.Context, srv *models.Server, dc docker.Client) error {
	if !srv.ProxyIsolationEnabled {
		removed, err := nodeguard.Remove(ctx, dc, ContainerName, nodeguard.Image(s.images), cleanupScript, guardCaps...)
		if removed && err == nil {
			logger.Info("proxy guard removed", "node", srv.Name)
		}
		return err
	}
	c, err := s.d.Clusters.FindByID(srv.ClusterID)
	if err != nil {
		return err
	}
	engine, err := dc.Engine(ctx)
	if err != nil {
		return err
	}
	deployed, err := nodeguard.Ensure(ctx, dc, s.spec(srv, hasGateway(c, srv), engine))
	if deployed {
		logger.Info("proxy guard deployed", "node", srv.Name)
	}
	return err
}

func (s *Service) ensureLogged(ctx context.Context, srv *models.Server, dc docker.Client) {
	if err := s.followCluster(srv); err != nil {
		logger.Warn("proxy guard: could not follow the cluster", "node", srv.Name, "error", err)
	}
	if err := s.Ensure(ctx, srv, dc); err != nil {
		logger.Warn("proxy guard: could not reconcile", "node", srv.Name, "enabled", srv.ProxyIsolationEnabled, "error", err)
	}
}

// OnConnect re-checks a node as soon as its agent reconnects.
func (s *Service) OnConnect(ctx context.Context, srv *models.Server, dc docker.Client) {
	ctx, cancel := context.WithTimeout(ctx, nodeguard.OpTimeout)
	defer cancel()
	s.ensureLogged(ctx, srv, dc)
}

// Sweep reconciles every reachable node.
func (s *Service) Sweep(ctx context.Context) error {
	return nodeguard.EachNode(ctx, s.d.Servers, s.d.Clients, s.ensureLogged)
}

// SetEnabled turns isolation on or off for a node; turning it on fails while a workload blocks it.
func (s *Service) SetEnabled(ctx context.Context, id uint, enabled bool) error {
	srv, err := s.d.Servers.FindByID(id)
	if err != nil {
		return ErrNodeNotFound
	}
	if !enabled && s.clusterIsolated(srv.ClusterID) {
		return ClusterManagedError{}
	}
	if enabled {
		blockers, err := s.blockers(srv)
		if err != nil {
			return err
		}
		if len(blockers) > 0 {
			return &BlockedError{Blockers: blockers}
		}
	}
	dc, err := s.d.Clients.For(srv.ID)
	if err != nil && enabled {
		return fmt.Errorf("node is not reachable: %w", err)
	}
	// Stored first, so a capability granted while the helper starts is already refused.
	if serr := s.d.Servers.SetProxyIsolation(id, enabled); serr != nil {
		return serr
	}
	srv.ProxyIsolationEnabled = enabled
	if err != nil {
		return nil // offline: the reconnect hook removes the helper
	}
	if err := s.Ensure(ctx, srv, dc); err != nil {
		if enabled {
			_ = s.d.Servers.SetProxyIsolation(id, false)
		}
		return err
	}
	if !enabled {
		// Also covers a helper someone removed by hand, which leaves its table behind.
		return nodeguard.CleanUp(ctx, dc, ContainerName, nodeguard.Image(s.images), cleanupScript, guardCaps...)
	}
	return nil
}

// Status reports what the node's helper last said, and what would stop isolation from being turned on.
func (s *Service) Status(ctx context.Context, id uint) (*Status, error) {
	srv, err := s.d.Servers.FindByID(id)
	if err != nil {
		return nil, ErrNodeNotFound
	}
	blockers, err := s.blockers(srv)
	if err != nil {
		return nil, err
	}
	st := &Status{Enabled: srv.ProxyIsolationEnabled, ClusterEnabled: s.clusterIsolated(srv.ClusterID),
		State: StateOff, Blockers: blockers}
	if !srv.ProxyIsolationEnabled {
		return st, nil
	}
	st.State = StateUnknown
	dc, err := s.d.Clients.For(srv.ID)
	if err != nil {
		st.Reason = "the node is not reachable"
		return st, nil
	}
	out, err := nodeguard.Query(ctx, dc, ContainerName, statusCommand)
	if err != nil {
		st.Reason = "the helper container is not answering"
		return st, nil
	}
	parseStatus(out, time.Now(), st)
	return st, nil
}

func parseStatus(out string, now time.Time, st *Status) {
	st.State, st.Dropped = StateUnknown, 0
	st.Reason = "the helper has not reported yet"
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "counter packets "); ok {
			n, _ := strconv.ParseInt(strings.Fields(rest)[0], 10, 64)
			st.Dropped += n
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "state":
			st.State = State(value)
		case "reason":
			st.Reason = value
		case "checked":
			if sec, err := strconv.ParseInt(value, 10, 64); err == nil {
				at := time.Unix(sec, 0).UTC()
				st.CheckedAt = &at
			}
		}
	}
	if st.CheckedAt != nil && now.Sub(*st.CheckedAt) > staleAfter {
		st.State, st.Reason = StateUnknown, "the helper stopped checking"
	}
}

func (s *Service) blockers(srv *models.Server) ([]Blocker, error) {
	out := []Blocker{}
	apps, err := s.d.Apps.ListWithGrants()
	if err != nil {
		return nil, err
	}
	for i := range apps {
		app := &apps[i]
		capability := models.NetworkForgingCapability(app.AddCapabilities)
		if capability == "" || !mayRunOn(app, srv) {
			continue
		}
		if n, err := s.d.Routes.CountByApp(app.ID); err != nil {
			return nil, err
		} else if n == 0 {
			continue
		}
		ws, err := s.d.Workspaces.FindByID(app.WorkspaceID)
		if err != nil {
			return nil, err
		}
		if !ws.System {
			out = append(out, Blocker{Kind: "app", ID: app.ID, Name: app.Name, WorkspaceID: ws.ID, Workspace: ws.Name,
				Reason: "has a route and holds " + capability})
		}
	}
	instances, err := s.d.Databases.ListAllInstances()
	if err != nil {
		return nil, err
	}
	for i := range instances {
		inst := &instances[i]
		if inst.ServerID != srv.ID && (inst.ServerID != 0 || !srv.IsLocal) {
			continue
		}
		if inst.NetworkName != "" && inst.NetworkName != node.AppNetwork {
			continue
		}
		name := ""
		if ws, err := s.d.Workspaces.FindByID(inst.WorkspaceID); err == nil {
			name = ws.Name
		}
		out = append(out, Blocker{Kind: "database", ID: inst.ID, Name: inst.Name, WorkspaceID: inst.WorkspaceID, Workspace: name,
			Reason: "is reached over the shared proxy network"})
	}
	return out, nil
}
