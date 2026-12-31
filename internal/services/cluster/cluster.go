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

// Package cluster drives Docker Swarm as the optional cluster mode, one swarm per cluster.
package cluster

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/netalloc"
	"github.com/miabi-io/miabi/internal/services/node"
	"github.com/miabi-io/miabi/internal/slug"
)

var (
	// ErrNotEnabled is returned when a cluster operation needs a swarm the cluster does not run.
	ErrNotEnabled = errors.New("cluster mode is not enabled")
	// ErrAdvertiseAddrRequired is returned when initializing a swarm without an advertise address.
	ErrAdvertiseAddrRequired = errors.New("an advertise address is required to enable cluster mode")
	// ErrManagerNode is returned when an operation that targets a member node is pointed at a manager.
	ErrManagerNode = errors.New("the manager node cannot be used for this operation")
	// ErrManagerAddrUnknown is returned when the manager's swarm address has not been detected yet.
	ErrManagerAddrUnknown = errors.New("manager swarm address is unknown; refresh cluster state")
	// ErrClusterNotFound is returned for a cluster id with no row.
	ErrClusterNotFound = errors.New("cluster not found")
	// A remote swarm's workspace networks exist only as overlays.
	ErrNodeHasWorkloads = errors.New("the node still has apps, databases or volumes; a remote swarm only takes and releases empty nodes")
	// ErrClusterHasWorkloads is returned when disabling a remote swarm that still holds workloads.
	ErrClusterHasWorkloads = errors.New("the cluster still has apps, databases or volumes; move or delete them before disabling Swarm")
	// ErrNodeInOtherSwarm is returned for a node whose engine already belongs to another swarm.
	ErrNodeInOtherSwarm = errors.New("the node is already in another swarm; remove it from that swarm first")
	// ErrSwarmUnsupported is returned for a node running Podman.
	ErrSwarmUnsupported           = errors.New("this node runs Podman, which has no Swarm mode; joining nodes, service apps and shared-storage failover need Docker Engine")
	ErrClusterHasForeignWorkloads = errors.New("this location still runs workloads belonging to other organizations; move or delete them before dedicating it")
	// Ownership decides who may see and place in a location, so it must not change as a form side effect.
	ErrDedicationAckRequired = errors.New("changing which organization a location is dedicated to must be acknowledged")
)

const (
	swarmStateActive = "active"
	// The global agent service skips these rather than opening a second tunnel for the same node.
	AgentLabel       = "miabi.agent"
	agentLabelDirect = "direct"
)

// NodeDocker resolves Docker clients per node (0/local = the manager engine).
type NodeDocker interface {
	For(serverID uint) (docker.Client, error)
	Local() docker.Client
	LocalID() uint
}

// Nodes is the slice of the node service the cluster service depends on.
type Nodes interface {
	List(ctx context.Context) ([]models.Server, error)
	Get(id uint) (*models.Server, error)
	SetSwarmNodeID(id uint, swarmNodeID string) error
	SetEngineVersion(swarmNodeID, version string) error
}

// Store reads and writes cluster rows. Satisfied by repositories.ClusterRepository.
type Store interface {
	List() ([]models.Cluster, error)
	FindDefault() (*models.Cluster, error)
	FindByID(id uint) (*models.Cluster, error)
	FindByName(name string) (*models.Cluster, error)
	FindByAgentTokenHash(hash string) (*models.Cluster, error)
	IDByUID(uid string) (uint, error)
	UpdateColumns(id uint, cols map[string]any) error
	CountWorkloads(clusterID uint) (int64, error)
	CountExternalApps(clusterID uint) (int64, error)
	CountForeignWorkloads(clusterID, orgID uint) (int64, error)
	WorkloadsByOrganization(clusterID uint) (map[uint]int64, error)
	ClearUnusableWorkspaceDefaults() (int64, error)
	CountServerWorkloadsByKind(serverID uint) (apps, databases, volumes int64, err error)
	CreateStandalone(srv *models.Server, name string) (*models.Cluster, error)
	AssignServer(serverID, clusterID uint) error
}

// Leader reports whether this process leads the control plane. Satisfied by *leader.Elector.
type Leader interface {
	Leading() bool
}

// swarmState is one cluster's swarm as its manager reported it at the last refresh.
type swarmState struct {
	info  docker.SwarmInfo
	nodes map[string]docker.SwarmNode
}

func (st swarmState) active() bool {
	return st.info.LocalNodeState == swarmStateActive && st.info.ControlAvailable
}

// Service tracks each cluster's swarm state and exposes cluster operations.
type Service struct {
	clients NodeDocker
	nodes   Nodes
	store   Store
	alloc   *netalloc.Service
	leader  Leader

	mu               sync.RWMutex
	states           map[uint]swarmState // by cluster id; the default cluster is kept under 0
	refreshedAt      time.Time
	defaultClusterID uint
	rechecked        map[uint]time.Time

	gatewayRedeployer func(context.Context, uint)
	setConnectivity   func(context.Context, uint, models.ServerConnectivity) error
	alignMu           sync.Mutex

	// So a gateway recreate can't leave clustered apps dark longer than a refresh interval.
	ingressReconciler func(context.Context) error
	nodeJoined        func(ctx context.Context, serverID uint, nodeName string, dc docker.Client)
	nodeCount         func(ctx context.Context, count int)
	gatewayListener   func(context.Context, uint)
	externalListener  func(context.Context, uint)
	externalCerts     ExternalCertificates
	// externalDomainEnv and externalProviderEnv pin the default cluster's external access from the environment.
	externalDomainEnv   string
	externalProviderEnv string
	// endpointModeListener switches a cluster's running services after its service endpoint mode changed.
	endpointModeListener func(context.Context, uint, models.ServiceEndpointMode)

	networkMigrator func(context.Context) error
	networkRollback func(context.Context) error
	networkPending  func() int

	// orgLabels names a dedicated cluster's organization; nil leaves it unnamed.
	orgLabels OrgLabels
	// orgAligner repoints an organization's default location after a cluster changed hands.
	orgAligner OrgDefaultAligner

	probeImages        NetCheckImages
	probeImageFallback string

	registrar          NodeRegistrar
	controlURL         string
	agentImages        NetCheckImages
	agentImageFallback string
}

// NewService builds the cluster service. Call Refresh once at boot to populate the swarm state.
func NewService(clients NodeDocker, nodes Nodes) *Service {
	return &Service{clients: clients, nodes: nodes, states: map[uint]swarmState{}}
}

// SetStore wires the cluster rows (nil-safe; nil leaves only the default cluster, unnamed).
func (s *Service) SetStore(st Store) { s.store = st }

// Non-leaders only read swarm state; without a leader every refresh writes.
func (s *Service) SetLeader(l Leader) { s.leader = l }

// Nil-safe.
func (s *Service) SetNetworkMigrator(migrate, rollback func(context.Context) error, pending func() int) {
	s.networkMigrator, s.networkRollback, s.networkPending = migrate, rollback, pending
}

// Hook failures never undo the join.
func (s *Service) SetNodeJoinedHook(fn func(ctx context.Context, serverID uint, nodeName string, dc docker.Client)) {
	s.mu.Lock()
	s.nodeJoined = fn
	s.mu.Unlock()
}

// Called on the leader after each refresh, with the nodes a licence's node allowance counts.
func (s *Service) SetNodeCountHook(fn func(ctx context.Context, count int)) {
	s.mu.Lock()
	s.nodeCount = fn
	s.mu.Unlock()
}

func (s *Service) SetIngressReconciler(fn func(context.Context) error) {
	s.mu.Lock()
	s.ingressReconciler = fn
	s.mu.Unlock()
}

// For installs already clustered when they upgraded; a remote swarm only holds overlays.
func (s *Service) ApplyNetworking(ctx context.Context, clusterID uint) error {
	if !s.isDefault(clusterID) {
		return nil
	}
	if !s.CapCluster() {
		return ErrNotEnabled
	}
	if s.networkMigrator == nil {
		return errors.New("workspace-network migration is not wired")
	}
	return s.networkMigrator(ctx)
}

// A failing workspace stays on its bridge rather than failing the whole enable.
func (s *Service) migrateNetworks(ctx context.Context) {
	if s.networkMigrator == nil {
		return
	}
	if err := s.networkMigrator(ctx); err != nil {
		logger.Warn("cluster enabled, but migrating workspace networks to overlays failed", "error", err)
	}
}

func (s *Service) isDefault(clusterID uint) bool {
	return clusterID == models.DefaultClusterID || clusterID == s.defaultID()
}

// defaultID caches the default cluster's id, which never changes once created.
func (s *Service) defaultID() uint {
	s.mu.RLock()
	id := s.defaultClusterID
	s.mu.RUnlock()
	if id != 0 || s.store == nil {
		return id
	}
	def, err := s.store.FindDefault()
	if err != nil {
		return 0
	}
	s.mu.Lock()
	s.defaultClusterID = def.ID
	s.mu.Unlock()
	return def.ID
}

func (s *Service) find(clusterID uint) (*models.Cluster, error) {
	if s.store == nil {
		if s.isDefault(clusterID) {
			return &models.Cluster{IsDefault: true}, nil
		}
		return nil, ErrClusterNotFound
	}
	c, err := s.store.FindByID(clusterID)
	if err != nil {
		return nil, ErrClusterNotFound
	}
	return c, nil
}

func (s *Service) inCluster(srv *models.Server, clusterID uint) bool {
	if s.isDefault(clusterID) {
		return s.isDefault(srv.ClusterID)
	}
	return srv.ClusterID == clusterID
}

func (s *Service) state(clusterID uint) swarmState {
	key := clusterID
	if s.isDefault(clusterID) {
		key = models.DefaultClusterID
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.states[key]
}

// CapCluster reports whether the default cluster's engine is a reachable swarm manager.
func (s *Service) CapCluster() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.states[models.DefaultClusterID].active()
}

// IsSwarm reports whether a cluster runs a swarm the control plane can drive right now.
func (s *Service) IsSwarm(clusterID uint) bool {
	if s.state(clusterID).active() {
		return true
	}
	return s.recheck(clusterID)
}

const recheckInterval = 10 * time.Second

// A boot refresh runs before agents reconnect, so a cached miss would hold until the next tick.
func (s *Service) recheck(clusterID uint) bool {
	if s.isDefault(clusterID) || s.store == nil {
		return false
	}
	s.mu.Lock()
	if last, ok := s.rechecked[clusterID]; ok && time.Since(last) < recheckInterval {
		s.mu.Unlock()
		return false
	}
	if s.rechecked == nil {
		s.rechecked = map[uint]time.Time{}
	}
	s.rechecked[clusterID] = time.Now()
	s.mu.Unlock()

	c, err := s.find(clusterID)
	if err != nil || c.Mode != models.ClusterModeSwarm {
		return false
	}
	mgr, err := s.remoteManager(c)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	info, err := mgr.Swarm(ctx)
	if err != nil {
		return false
	}
	st := s.readSwarm(ctx, mgr, info)
	if !st.active() {
		return false
	}
	s.mu.Lock()
	// Copy-on-write: readers iterate s.states after releasing the lock.
	next := make(map[uint]swarmState, len(s.states)+1)
	for id, v := range s.states {
		next[id] = v
	}
	next[clusterID] = st
	s.states = next
	s.mu.Unlock()
	return true
}

// AnySwarm reports whether any cluster runs a swarm, which is when the service runtime can be offered.
func (s *Service) AnySwarm() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, st := range s.states {
		if st.active() {
			return true
		}
	}
	return false
}

func (s *Service) Manager(_ context.Context, clusterID uint) (docker.Client, error) {
	if s.isDefault(clusterID) {
		return s.clients.Local(), nil
	}
	c, err := s.find(clusterID)
	if err != nil {
		return nil, err
	}
	if c.Mode != models.ClusterModeSwarm {
		return s.clients.For(c.ManagerServerID)
	}
	return s.remoteManager(c)
}

func (s *Service) remoteManager(c *models.Cluster) (docker.Client, error) {
	dc, err := s.clients.For(c.ManagerServerID)
	if err == nil {
		return dc, nil
	}
	st := s.state(c.ID)
	servers, lerr := s.nodes.List(context.Background())
	if lerr != nil {
		return nil, err
	}
	for i := range servers {
		srv := &servers[i]
		if srv.ClusterID != c.ID || srv.ID == c.ManagerServerID || srv.SwarmNodeID == "" {
			continue
		}
		if n, ok := st.nodes[srv.SwarmNodeID]; ok && n.Role == "manager" {
			if alt, aerr := s.clients.For(srv.ID); aerr == nil {
				return alt, nil
			}
		}
	}
	return nil, err
}

// Status is a cluster's swarm status as surfaced to the console.
type Status struct {
	// Enabled reports whether the cluster runs a swarm the control plane can drive.
	Enabled bool `json:"enabled"`
	// Name is the cluster's display name.
	Name string `json:"name,omitempty"`
	// LocalNodeState is the manager engine's swarm state (inactive on plain Docker).
	LocalNodeState string `json:"local_node_state"`
	// ManagerAddr is the address the manager advertises to swarm peers.
	ManagerAddr string `json:"manager_addr,omitempty"`
	NodeID      string `json:"node_id,omitempty"`
	Managers    int    `json:"managers"`
	Nodes       int    `json:"nodes"`
	// IngressNetwork is the attachable overlay a gateway joins to reach service VIPs; set only in cluster mode.
	IngressNetwork string `json:"ingress_network,omitempty"`
	// Bridges have no cross-node connectivity until cluster networking is applied.
	NetworksPending int `json:"networks_pending,omitempty"`
	// Without agents, swarm members run tasks Miabi cannot see into.
	AgentsDeployed bool `json:"agents_deployed"`
	AgentTasks     int  `json:"agent_tasks,omitempty"`
	// AgentInsecureTLS is true when those agents skip verification of the control plane's certificate.
	AgentInsecureTLS bool `json:"agent_insecure_tls,omitempty"`
	// AgentCustomCA is true when the agents verify against an operator-supplied CA.
	AgentCustomCA bool `json:"agent_custom_ca,omitempty"`
	// AgentCACertPath is set when that CA is a file that must exist on every node.
	AgentCACertPath string `json:"agent_ca_cert_path,omitempty"`
	Error           string `json:"error,omitempty"`
	// Engine is the manager node's container engine, docker or podman; empty until it was read.
	Engine string `json:"engine,omitempty"`
}

// Status returns a cluster's last-refreshed swarm status.
func (s *Service) Status(clusterID uint) Status {
	st := s.state(clusterID)
	out := Status{
		Enabled:        st.active(),
		LocalNodeState: st.info.LocalNodeState,
		ManagerAddr:    st.info.NodeAddr,
		NodeID:         st.info.NodeID,
		Managers:       st.info.Managers,
		Nodes:          st.info.Nodes,
		Error:          st.info.Error,
		Engine:         st.info.Engine,
	}
	if s.isDefault(clusterID) {
		out.Name = s.Name()
		if out.Enabled && s.networkPending != nil {
			out.NetworksPending = s.networkPending()
		}
	} else if c, err := s.find(clusterID); err == nil {
		out.Name = c.Label()
	}
	if out.Enabled {
		out.IngressNetwork = node.IngressOverlay
	}
	return out
}

// Cheap and safe on plain Docker.
func (s *Service) Refresh(ctx context.Context) {
	local := s.clients.Local()
	info, err := local.Swarm(ctx)
	if err != nil {
		logger.Warn("failed to read swarm state", "error", err)
		info = docker.SwarmInfo{}
	}
	states := s.refreshRemote(ctx)
	states[models.DefaultClusterID] = s.readSwarm(ctx, local, info)

	s.mu.Lock()
	s.states = states
	s.refreshedAt = time.Now()
	ingress := s.ingressReconciler
	s.mu.Unlock()
	if s.leader != nil && !s.leader.Leading() {
		return
	}
	s.recordEngineVersions(states)
	s.reportNodeCount(ctx)
	s.syncDefaultMode(info)
	s.reconcileMembership(ctx, states)
	for id, st := range states {
		if id != models.DefaultClusterID && st.active() {
			s.AttachGateway(ctx, id)
		}
	}
	s.reassertPoolLabels(ctx)

	if info.NodeID != "" {
		if id := s.clients.LocalID(); id != 0 {
			if serr := s.nodes.SetSwarmNodeID(id, info.NodeID); serr != nil {
				logger.Warn("failed to persist manager swarm node id", "error", serr)
			}
		}
	}
	if ingress != nil && info.ControlAvailable {
		if err := ingress(ctx); err != nil {
			logger.Warn("failed to reconcile cluster ingress gateway", "error", err)
		}
	}
}

func (s *Service) readSwarm(ctx context.Context, mgr docker.Client, info docker.SwarmInfo) swarmState {
	st := swarmState{info: info, nodes: map[string]docker.SwarmNode{}}
	if !info.ControlAvailable {
		return st
	}
	list, err := mgr.SwarmNodes(ctx)
	if err != nil {
		logger.Warn("failed to list swarm nodes", "error", err)
		return st
	}
	for _, n := range list {
		st.nodes[n.ID] = n
	}
	return st
}

// So a daemon too old for the SDK is flagged even without a client for it.
func (s *Service) recordEngineVersions(states map[uint]swarmState) {
	for _, st := range states {
		for _, n := range st.nodes {
			if n.EngineVersion == "" {
				continue
			}
			if err := s.nodes.SetEngineVersion(n.ID, n.EngineVersion); err != nil {
				logger.Warn("failed to persist node engine version", "swarm_node_id", n.ID, "error", err)
			}
		}
	}
}

func (s *Service) refreshRemote(ctx context.Context) map[uint]swarmState {
	out := map[uint]swarmState{}
	if s.store == nil {
		return out
	}
	clusters, err := s.store.List()
	if err != nil {
		logger.Warn("failed to list clusters", "error", err)
		return out
	}
	for i := range clusters {
		c := &clusters[i]
		if c.IsDefault || c.Mode != models.ClusterModeSwarm {
			continue
		}
		mgr, err := s.remoteManager(c)
		if err != nil {
			out[c.ID] = swarmState{info: docker.SwarmInfo{Error: "no manager of this cluster is connected"}}
			continue
		}
		info, err := mgr.Swarm(ctx)
		if err != nil {
			out[c.ID] = swarmState{info: docker.SwarmInfo{Error: err.Error()}}
			continue
		}
		out[c.ID] = s.readSwarm(ctx, mgr, info)
	}
	return out
}

// However the node got there: console join, manual `docker swarm join`, or the agent service.
func (s *Service) reconcileMembership(ctx context.Context, states map[uint]swarmState) {
	if s.store == nil {
		return
	}
	servers, err := s.nodes.List(ctx)
	if err != nil {
		return
	}
	for i := range servers {
		srv := &servers[i]
		if srv.IsLocal || srv.SwarmNodeID == "" {
			continue
		}
		for key, st := range states {
			if _, ok := st.nodes[srv.SwarmNodeID]; !ok {
				continue
			}
			target := key
			if key == models.DefaultClusterID {
				target = s.defaultID()
			}
			if target != 0 && srv.ClusterID != target {
				if err := s.store.AssignServer(srv.ID, target); err != nil {
					logger.Warn("failed to move a swarm member into its cluster", "node", srv.Name, "cluster", target, "error", err)
				} else {
					logger.Info("moved a swarm member into its cluster", "node", srv.Name, "cluster", target)
				}
			}
			break
		}
	}
	clusters, err := s.store.List()
	if err != nil {
		return
	}
	for i := range clusters {
		if !clusters[i].IsDefault && states[clusters[i].ID].active() {
			s.alignConnectivity(ctx, &clusters[i])
		}
	}
}

// The default cluster's mode is auto-detected from the local engine, not configured.
func (s *Service) syncDefaultMode(info docker.SwarmInfo) {
	if s.store == nil {
		return
	}
	def, err := s.store.FindDefault()
	if err != nil {
		return
	}
	mode := models.ClusterModeStandalone
	if info.LocalNodeState == swarmStateActive && info.ControlAvailable {
		mode = models.ClusterModeSwarm
	}
	if def.Mode != mode {
		if err := s.store.UpdateColumns(def.ID, map[string]any{"mode": mode}); err != nil {
			logger.Warn("failed to record the default cluster's mode", "mode", mode, "error", err)
		}
	}
}

func (s *Service) reportNodeCount(ctx context.Context) {
	s.mu.RLock()
	fn := s.nodeCount
	s.mu.RUnlock()
	if fn == nil {
		return
	}
	servers, err := s.nodes.List(ctx)
	if err != nil {
		logger.Warn("failed to count nodes for the license allowance", "error", err)
		return
	}
	s.Enrich(servers)
	fn(ctx, CountAllowanceNodes(servers))
}

// CountAllowanceNodes counts nodes besides the control plane that can take work: online, not cordoned, active in a swarm.
func CountAllowanceNodes(servers []models.Server) int {
	n := 0
	for _, srv := range servers {
		if srv.IsLocal || srv.Status != models.ServerStatusOnline {
			continue
		}
		if srv.Cordoned || (srv.InSwarm && srv.SwarmAvailability != "active") {
			continue
		}
		n++
	}
	return n
}

// RefreshLoop refreshes swarm state on the given interval until ctx is done.
func (s *Service) RefreshLoop(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Refresh(ctx)
		}
	}
}

// A node outside every swarm shows as standalone while any cluster runs one.
func (s *Service) Enrich(servers []models.Server) {
	s.markNodeDedication(servers)
	s.mu.RLock()
	states := s.states
	s.mu.RUnlock()
	anyActive := false
	for _, st := range states {
		anyActive = anyActive || st.active()
	}
	for i := range servers {
		srv := &servers[i]
		key := srv.ClusterID
		if s.isDefault(key) {
			key = models.DefaultClusterID
		}
		st, ok := states[key]
		if !ok || !st.active() {
			if anyActive {
				srv.SwarmRole = "standalone"
			}
			continue
		}
		id := srv.SwarmNodeID
		if id == "" && srv.IsLocal {
			id = st.info.NodeID
		}
		n, found := st.nodes[id]
		if !found || id == "" {
			n, found = matchByHostname(st.nodes, srv)
		}
		if !found {
			srv.SwarmRole = "standalone"
			continue
		}
		srv.InSwarm = true
		srv.SwarmRole = roleOf(n)
		srv.SwarmAvailability = n.Availability
		srv.SwarmState = n.State
	}
}

// roleOf maps a swarm node to the role shown in the UI: "leader", "manager" or "worker".
func roleOf(n docker.SwarmNode) string {
	if n.Leader {
		return "leader"
	}
	if n.Role != "" {
		return n.Role
	}
	return "worker"
}

// Fallback before the swarm id is stored; the label is often the hostname while the handle is slugified.
func matchByHostname(swarmNodes map[string]docker.SwarmNode, srv *models.Server) (docker.SwarmNode, bool) {
	candidates := []string{srv.DisplayName, srv.Name}
	for _, n := range swarmNodes {
		for _, c := range candidates {
			if c != "" && strings.EqualFold(n.Hostname, c) {
				return n, true
			}
		}
	}
	return docker.SwarmNode{}, false
}

// advertiseAddr is ignored when adopting a swarm the engine already manages.
func (s *Service) Enable(ctx context.Context, clusterID uint, advertiseAddr string) (Status, error) {
	if s.isDefault(clusterID) {
		return s.enableDefault(ctx, advertiseAddr)
	}
	c, err := s.find(clusterID)
	if err != nil {
		return Status{}, err
	}
	return s.enableRemote(ctx, c, advertiseAddr)
}

func (s *Service) enableDefault(ctx context.Context, advertiseAddr string) (Status, error) {
	local := s.clients.Local()
	info, err := local.Swarm(ctx)
	if err != nil {
		return Status{}, err
	}
	if info.Engine == docker.EnginePodman {
		return Status{}, ErrSwarmUnsupported
	}
	if info.LocalNodeState == swarmStateActive {
		s.Refresh(ctx)
		if !s.CapCluster() {
			return Status{}, errors.New("docker is in swarm mode but this engine is not a reachable manager")
		}
		labelDirect(ctx, local, info.NodeID)
		s.ensureIngressOverlay(ctx, local)
		s.migrateNetworks(ctx)
		logger.Info("adopted existing docker swarm", "node_id", info.NodeID)
		return s.Status(models.DefaultClusterID), nil
	}
	addr := strings.TrimSpace(advertiseAddr)
	if addr == "" {
		return Status{}, ErrAdvertiseAddrRequired
	}
	nodeID, err := local.SwarmInit(ctx, docker.SwarmInitRequest{AdvertiseAddr: addr})
	if err != nil {
		return Status{}, err
	}
	logger.Info("initialized docker swarm", "node_id", nodeID, "advertise", addr)
	s.Refresh(ctx)
	labelDirect(ctx, local, nodeID)
	s.ensureIngressOverlay(ctx, local)
	// Refresh first: the migration refuses to run until CapCluster() is true.
	s.migrateNetworks(ctx)
	return s.Status(models.DefaultClusterID), nil
}

func (s *Service) enableRemote(ctx context.Context, c *models.Cluster, advertiseAddr string) (Status, error) {
	if c.Mode == models.ClusterModeSwarm {
		s.Refresh(ctx)
		return s.Status(c.ID), nil
	}
	if err := s.requireEmptyNode(c.ManagerServerID, EnableSwarmAction); err != nil {
		return Status{}, err
	}
	dc, err := s.clients.For(c.ManagerServerID)
	if err != nil {
		return Status{}, err
	}
	info, err := dc.Swarm(ctx)
	if err != nil {
		return Status{}, err
	}
	if info.Engine == docker.EnginePodman {
		return Status{}, ErrSwarmUnsupported
	}
	nodeID := info.NodeID
	switch {
	case info.LocalNodeState == swarmStateActive && !info.ControlAvailable:
		return Status{}, ErrNodeInOtherSwarm
	case info.LocalNodeState != swarmStateActive:
		addr := strings.TrimSpace(advertiseAddr)
		if addr == "" {
			return Status{}, ErrAdvertiseAddrRequired
		}
		if nodeID, err = dc.SwarmInit(ctx, docker.SwarmInitRequest{AdvertiseAddr: addr}); err != nil {
			return Status{}, err
		}
		logger.Info("initialized docker swarm", "cluster", c.Name, "node_id", nodeID, "advertise", addr)
	default:
		logger.Info("adopted existing docker swarm", "cluster", c.Name, "node_id", nodeID)
	}
	_ = s.nodes.SetSwarmNodeID(c.ManagerServerID, nodeID)
	labelDirect(ctx, dc, nodeID)
	s.ensureIngressOverlay(ctx, dc)
	if err := s.store.UpdateColumns(c.ID, map[string]any{
		"mode":              models.ClusterModeSwarm,
		"ingress_server_id": c.ManagerServerID,
	}); err != nil {
		return Status{}, err
	}
	s.Refresh(ctx)
	return s.Status(c.ID), nil
}

// Best-effort: the deploy path creates it too.
func (s *Service) ensureIngressOverlay(ctx context.Context, mgr docker.Client) {
	if err := s.alloc.EnsureIngressOverlay(ctx, mgr, node.IngressOverlay); err != nil {
		logger.Warn("failed to ensure cluster ingress overlay", "network", node.IngressOverlay, "error", err)
	}
}

func labelDirect(ctx context.Context, mgr docker.Client, swarmNodeID string) {
	if swarmNodeID == "" {
		return
	}
	if err := mgr.SwarmNodeSetLabel(ctx, swarmNodeID, AgentLabel, agentLabelDirect); err != nil {
		logger.Warn("failed to label a directly connected swarm node", "swarm_node_id", swarmNodeID, "error", err)
	}
}

// Members leave first and each becomes its own standalone cluster; the manager leaves last.
func (s *Service) Disable(ctx context.Context, clusterID uint) error {
	if s.isDefault(clusterID) {
		return s.disableDefault(ctx)
	}
	c, err := s.find(clusterID)
	if err != nil {
		return err
	}
	return s.disableRemote(ctx, c)
}

func (s *Service) disableDefault(ctx context.Context) error {
	if !s.CapCluster() {
		return ErrNotEnabled
	}
	// Overlays die with the swarm, so workspaces must be back on bridges first; this step must not be best-effort.
	if s.networkRollback != nil {
		if err := s.networkRollback(ctx); err != nil {
			return fmt.Errorf("could not move workspace networks back to bridges; cluster mode left enabled: %w", err)
		}
	}
	s.leaveMembers(ctx, models.DefaultClusterID, 0)
	if err := s.clients.Local().SwarmLeave(ctx, true); err != nil {
		return err
	}
	logger.Info("left docker swarm (cluster mode disabled)")
	s.Refresh(ctx)
	return nil
}

func (s *Service) disableRemote(ctx context.Context, c *models.Cluster) error {
	if !s.IsSwarm(c.ID) {
		return ErrNotEnabled
	}
	n, err := s.store.CountWorkloads(c.ID)
	if err != nil {
		return err
	}
	if n > 0 {
		return ErrClusterHasWorkloads
	}
	dc, err := s.clients.For(c.ManagerServerID)
	if err != nil {
		return err
	}
	s.leaveMembers(ctx, c.ID, c.ManagerServerID)
	if err := dc.SwarmLeave(ctx, true); err != nil {
		return err
	}
	_ = s.nodes.SetSwarmNodeID(c.ManagerServerID, "")
	if err := s.store.UpdateColumns(c.ID, map[string]any{
		"mode":             models.ClusterModeStandalone,
		"agent_token_hash": "",
	}); err != nil {
		return err
	}
	logger.Info("left docker swarm", "cluster", c.Name)
	s.Refresh(ctx)
	return nil
}

func (s *Service) leaveMembers(ctx context.Context, clusterID, managerServerID uint) {
	servers, err := s.nodes.List(ctx)
	if err != nil {
		return
	}
	s.Enrich(servers)
	for i := range servers {
		srv := &servers[i]
		if srv.IsLocal || srv.ID == managerServerID || !srv.InSwarm || !s.inCluster(srv, clusterID) {
			continue
		}
		if lerr := s.LeaveNode(ctx, srv.ID, true); lerr != nil {
			logger.Warn("failed to remove a node before disabling the swarm", "node", srv.ID, "error", lerr)
		}
	}
}

// Idempotent: a node already in this swarm just has its swarm id reconciled.
func (s *Service) JoinNode(ctx context.Context, clusterID, serverID uint) error {
	if !s.IsSwarm(clusterID) {
		return ErrNotEnabled
	}
	c, err := s.find(clusterID)
	if err != nil {
		return err
	}
	srv, err := s.nodes.Get(serverID)
	if err != nil {
		return err
	}
	if srv.IsLocal || (!c.IsDefault && srv.ID == c.ManagerServerID) {
		return ErrManagerNode
	}
	moving := !s.inCluster(srv, clusterID)
	if moving {
		if s.IsSwarm(srv.ClusterID) {
			return ErrNodeInOtherSwarm
		}
		if !c.IsDefault {
			if err := s.requireEmptyNode(serverID, JoinAction); err != nil {
				return err
			}
		}
	}
	dc, err := s.clients.For(serverID)
	if err != nil {
		return err
	}
	mgr, err := s.Manager(ctx, clusterID)
	if err != nil {
		return err
	}
	cur, cerr := dc.Swarm(ctx)
	if cerr == nil && cur.Engine == docker.EnginePodman {
		return ErrSwarmUnsupported
	}
	if cerr == nil && cur.LocalNodeState == swarmStateActive {
		if !isMember(ctx, mgr, cur.NodeID) {
			return ErrNodeInOtherSwarm
		}
	} else {
		tokens, err := mgr.SwarmJoinTokens(ctx)
		if err != nil {
			return err
		}
		remote, err := s.managerRemoteAddr(clusterID)
		if err != nil {
			return err
		}
		if err := dc.SwarmJoin(ctx, docker.SwarmJoinRequest{RemoteAddrs: []string{remote}, JoinToken: tokens.Worker}); err != nil {
			return err
		}
		logger.Info("joined node to swarm", "cluster", c.Name, "node", serverID, "name", srv.Name)
		cur, cerr = dc.Swarm(ctx)
	}
	if cerr == nil && cur.NodeID != "" {
		_ = s.nodes.SetSwarmNodeID(serverID, cur.NodeID)
		labelDirect(ctx, mgr, cur.NodeID)
	}
	if moving && s.store != nil && c.ID != 0 {
		if err := s.store.AssignServer(serverID, c.ID); err != nil {
			return fmt.Errorf("the node joined the swarm, but could not be moved into the cluster: %w", err)
		}
	}
	s.Refresh(ctx)
	s.mu.Lock()
	joined := s.nodeJoined
	s.mu.Unlock()
	if joined != nil {
		joined(ctx, serverID, srv.Name, dc)
	}
	return nil
}

func isMember(ctx context.Context, mgr docker.Client, swarmNodeID string) bool {
	if swarmNodeID == "" {
		return false
	}
	nodes, err := mgr.SwarmNodes(ctx)
	if err != nil {
		return false
	}
	for _, n := range nodes {
		if n.ID == swarmNodeID {
			return true
		}
	}
	return false
}

type Member struct {
	docker.SwarmNode
	// Managed is true when this swarm node maps to a Miabi node.
	Managed bool `json:"managed"`
	// ServerID / ServerName identify the mapped Miabi node (when Managed).
	ServerID   uint   `json:"server_id,omitempty"`
	ServerName string `json:"server_name,omitempty"`
	// IsManager marks the node the control plane drives this swarm through.
	IsManager bool `json:"is_manager"`
}

func (s *Service) Members(ctx context.Context, clusterID uint) ([]Member, error) {
	if !s.IsSwarm(clusterID) {
		return []Member{}, nil
	}
	c, err := s.find(clusterID)
	if err != nil {
		return nil, err
	}
	mgr, err := s.Manager(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	list, err := mgr.SwarmNodes(ctx)
	if err != nil {
		return nil, err
	}
	servers, _ := s.nodes.List(ctx)
	bySwarmID := map[string]*models.Server{}
	for i := range servers {
		if servers[i].SwarmNodeID != "" {
			bySwarmID[servers[i].SwarmNodeID] = &servers[i]
		}
	}
	out := make([]Member, 0, len(list))
	for _, n := range list {
		m := Member{SwarmNode: n}
		srv := bySwarmID[n.ID]
		if srv == nil {
			for i := range servers {
				if servers[i].SwarmNodeID != "" {
					continue
				}
				if strings.EqualFold(servers[i].DisplayName, n.Hostname) ||
					strings.EqualFold(servers[i].Name, n.Hostname) {
					srv = &servers[i]
					break
				}
			}
		}
		if srv != nil {
			m.Managed = true
			m.ServerID = srv.ID
			m.ServerName = srv.Label()
			m.IsManager = (c.IsDefault && srv.IsLocal) || (!c.IsDefault && srv.ID == c.ManagerServerID)
		}
		out = append(out, m)
	}
	return out, nil
}

// ErrInvalidAvailability is returned for an availability outside active/pause/drain.
var ErrInvalidAvailability = errors.New("availability must be active, pause or drain")

// pause keeps existing tasks without placing more; drain reschedules existing tasks off the node.
func (s *Service) SetAvailability(ctx context.Context, clusterID uint, swarmNodeID, availability string) error {
	if !s.IsSwarm(clusterID) {
		return ErrNotEnabled
	}
	switch availability {
	case "active", "pause", "drain":
	default:
		return ErrInvalidAvailability
	}
	mgr, err := s.Manager(ctx, clusterID)
	if err != nil {
		return err
	}
	if err := mgr.SwarmNodeAvailability(ctx, swarmNodeID, availability); err != nil {
		return err
	}
	logger.Info("swarm node availability changed", "node", swarmNodeID, "availability", availability)
	s.Refresh(ctx)
	return nil
}

func (s *Service) MirrorCordon(ctx context.Context, serverID uint, cordoned bool) error {
	srv, err := s.nodes.Get(serverID)
	if err != nil || !s.IsSwarm(srv.ClusterID) {
		return nil
	}
	nodeID := s.swarmNodeIDOf(srv)
	if nodeID == "" {
		return nil
	}
	want := "active"
	if cordoned {
		if s.state(srv.ClusterID).nodes[nodeID].Availability == "drain" {
			return nil
		}
		want = "pause"
	}
	return s.SetAvailability(ctx, srv.ClusterID, nodeID, want)
}

// MirrorDrain makes Swarm move its service tasks off the node too.
func (s *Service) MirrorDrain(ctx context.Context, serverID uint) error {
	srv, err := s.nodes.Get(serverID)
	if err != nil || !s.IsSwarm(srv.ClusterID) {
		return nil
	}
	nodeID := s.swarmNodeIDOf(srv)
	if nodeID == "" {
		return nil
	}
	return s.SetAvailability(ctx, srv.ClusterID, nodeID, "drain")
}

func (s *Service) swarmNodeIDOf(srv *models.Server) string {
	if srv.SwarmNodeID != "" {
		return srv.SwarmNodeID
	}
	if srv.IsLocal {
		return s.state(srv.ClusterID).info.NodeID
	}
	return ""
}

// Only a manager can answer this, the only way to see an unmanaged node's workload.
func (s *Service) Tasks(ctx context.Context, clusterID uint, swarmNodeID string) ([]docker.SwarmTask, error) {
	if !s.IsSwarm(clusterID) {
		return []docker.SwarmTask{}, nil
	}
	mgr, err := s.Manager(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	return mgr.SwarmTasks(ctx, swarmNodeID)
}

// For nodes not reachable over the agent tunnel.
type JoinInstructions struct {
	// WorkerToken is the swarm worker join token (a secret; admin-only).
	WorkerToken string `json:"worker_token"`
	// ManagerAddr is the manager address the host dials to join (host:port).
	ManagerAddr string `json:"manager_addr"`
	// Command is a ready-to-run `docker swarm join` command.
	Command string `json:"command"`
}

// JoinInstructions returns a cluster's manual join command, fetched live from the swarm (never persisted).
func (s *Service) JoinInstructions(ctx context.Context, clusterID uint) (JoinInstructions, error) {
	if !s.IsSwarm(clusterID) {
		return JoinInstructions{}, ErrNotEnabled
	}
	mgr, err := s.Manager(ctx, clusterID)
	if err != nil {
		return JoinInstructions{}, err
	}
	tokens, err := mgr.SwarmJoinTokens(ctx)
	if err != nil {
		return JoinInstructions{}, err
	}
	remote, err := s.managerRemoteAddr(clusterID)
	if err != nil {
		return JoinInstructions{}, err
	}
	return JoinInstructions{
		WorkerToken: tokens.Worker,
		ManagerAddr: remote,
		Command:     fmt.Sprintf("docker swarm join --token %s %s", tokens.Worker, remote),
	}, nil
}

// Never joins a node that was never a member.
func (s *Service) ReaffirmNode(ctx context.Context, serverID uint) {
	srv, err := s.nodes.Get(serverID)
	if err != nil || srv.IsLocal || srv.SwarmNodeID == "" || !s.IsSwarm(srv.ClusterID) {
		return
	}
	dc, err := s.clients.For(serverID)
	if err != nil {
		return
	}
	if cur, cerr := dc.Swarm(ctx); cerr != nil || cur.LocalNodeState == swarmStateActive {
		return
	}
	if jerr := s.JoinNode(ctx, srv.ClusterID, serverID); jerr != nil {
		logger.Warn("failed to reaffirm node swarm membership", "node", serverID, "error", jerr)
	}
}

func (s *Service) LeaveNode(ctx context.Context, serverID uint, force bool) error {
	srv, err := s.nodes.Get(serverID)
	if err != nil {
		return err
	}
	if srv.IsLocal {
		return ErrManagerNode
	}
	c, cerr := s.find(srv.ClusterID)
	if cerr == nil && !c.IsDefault {
		if srv.ID == c.ManagerServerID {
			return ErrManagerNode
		}
		if err := s.requireEmptyNode(serverID, LeaveAction); err != nil {
			return err
		}
	}
	wasSwarm := s.IsSwarm(srv.ClusterID)
	swarmNodeID := srv.SwarmNodeID
	if dc, derr := s.clients.For(serverID); derr == nil {
		if lerr := dc.SwarmLeave(ctx, force); lerr != nil {
			return lerr
		}
	} else if !force {
		return derr
	}
	if swarmNodeID != "" && wasSwarm {
		if mgr, merr := s.Manager(ctx, srv.ClusterID); merr == nil {
			if rerr := mgr.SwarmNodeRemove(ctx, swarmNodeID, true); rerr != nil {
				logger.Warn("failed to remove node from swarm list", "node", serverID, "swarm_node", swarmNodeID, "error", rerr)
			}
		}
	}
	_ = s.nodes.SetSwarmNodeID(serverID, "")
	if wasSwarm {
		s.giveStandaloneCluster(srv)
	}
	logger.Info("removed node from swarm", "node", serverID, "name", srv.Name)
	s.Refresh(ctx)
	return nil
}

func (s *Service) giveStandaloneCluster(srv *models.Server) {
	if s.store == nil {
		return
	}
	name, err := slug.Unique(srv.Name, "node", func(c string) (bool, error) {
		_, ferr := s.store.FindByName(c)
		return ferr == nil, nil
	})
	if err == nil {
		_, err = s.store.CreateStandalone(srv, name)
	}
	if err != nil {
		logger.Warn("the node left the swarm, but could not get a standalone cluster", "node", srv.ID, "error", err)
	}
}

func (s *Service) managerRemoteAddr(clusterID uint) (string, error) {
	addr := strings.TrimSpace(s.state(clusterID).info.NodeAddr)
	if addr == "" {
		return "", ErrManagerAddrUnknown
	}
	if !strings.Contains(addr, ":") {
		addr += ":2377"
	}
	return addr, nil
}
