import api, { sseUrl } from './client'
import type { AgentState, ApiResponse, Server, ServerConnectivity, Container, ContainerStat, NodeStats, NodeHostMetrics, NodePortUsage, DockerVolume, DockerNetwork, GatewayStatus, GatewayCandidate, GatewayUpdateProgress } from './types'

// --- import of existing Docker resources ---

export interface ImportablePort {
  container_port: number
  protocol: string
  host_port?: number
}

export interface ImportableContainer {
  id: string
  name: string
  image: string
  tag: string
  state: string
  ports?: ImportablePort[]
  env_count: number
  secret_env_keys?: string[]
  volumes?: string[]
  skipped_mounts?: string[]
  networks?: string[]
  restart_policy: string
  memory_bytes: number
  nano_cpus: number
  command?: string[]
  compose_project?: string
  compose_service?: string
  suggested_name: string
  already_imported: boolean
}

export interface ImportableVolume {
  name: string
  driver: string
  used_by?: string[]
  already_imported: boolean
}

export interface ImportableNetwork {
  name: string
  driver: string
  used_by?: string[]
  already_imported: boolean
}

export interface ImportableResources {
  containers: ImportableContainer[]
  volumes: ImportableVolume[]
  networks: ImportableNetwork[]
}

export type ImportMode = 'adopt' | 'reconcile'

export interface ImportItem {
  kind: 'container' | 'volume' | 'network'
  ref: string
  app_name?: string
  mode?: ImportMode
  // stack_name groups a container under a Stack (typically its compose project).
  stack_name?: string
}

export interface ImportPayload {
  workspace_id: number
  stack_name?: string
  items: ImportItem[]
}

export interface ImportItemResult {
  kind: string
  ref: string
  status: 'imported' | 'skipped' | 'failed'
  message?: string
  app_id?: number
}

export interface ImportResult {
  stack_ids?: Record<string, number>
  items: ImportItemResult[]
}

export interface NodeGatewayConfig {
  config: string
  default: string
  is_default: boolean
}

// `online` drives the status badge; the rest fills the row without a refetch.
export interface NodeStatusEvent {
  id: number
  name: string
  online: boolean
  status: string
  agent_version?: string
  last_seen_at?: string
  agent_state?: AgentState
  agent_latest_version?: string
  agent_update_security?: boolean
}

// --- housekeeping (reclaim, drift & sync) ---

export interface DiskUsageCategory {
  count: number
  active: number
  total_bytes: number
  reclaimable_bytes: number
}

export interface NodeDiskUsage {
  images: DiskUsageCategory
  containers: DiskUsageCategory
  volumes: DiskUsageCategory
  build_cache: DiskUsageCategory
}

export interface ReclaimCategoryStat {
  count: number
  bytes: number
}

// Shared by node housekeeping and the platform-wide reconciliation report, which adds replaced volumes and gateways.
export interface DriftItem {
  class: 'orphan' | 'missing' | 'untracked' | 'replaced' | 'stopped' | 'start_failed'
  kind: 'container' | 'volume' | 'service' | 'config' | 'gateway'
  ref: string
  name: string
  image?: string
  state?: string
  owner_kind?: string
  owner_id?: number
  // 'none' is drift Miabi must report but may not touch, because something else owns the resource.
  action: 'remove' | 'redeploy' | 'import' | 'restore' | 'none'
}

export interface HousekeepingReport {
  node_id: number
  disk: NodeDiskUsage
  reclaim: {
    dangling_images: ReclaimCategoryStat
    build_cache: ReclaimCategoryStat
    // Less than `docker system df` "reclaimable": anything a Miabi record still names is excluded.
    unused_images: ReclaimCategoryStat
    unused_volumes: ReclaimCategoryStat
  }
  drift: {
    orphans: DriftItem[]
    missing: DriftItem[]
    untracked: DriftItem[]
  }
}

export interface ReclaimSelection {
  dangling_images: boolean
  build_cache: boolean
  unused_images: boolean
  unused_volumes: boolean
}

export interface HousekeepingSelection {
  reclaim: ReclaimSelection
  orphans: { kind: string; ref: string }[]
  // Workloads to redeploy, through the ordinary deploy path.
  missing?: { kind: string; ref: string }[]
}

export interface HousekeepingPlan {
  reclaim: ReclaimSelection
  dangling_images: ReclaimCategoryStat
  build_cache: ReclaimCategoryStat
  unused_images: ReclaimCategoryStat
  unused_volumes: ReclaimCategoryStat
  // Every guarded resource the apply would remove, so the preview can be checked item by item.
  unused_image_refs?: string[]
  unused_volume_names?: string[]
  orphans: DriftItem[]
  missing?: DriftItem[]
  estimated_bytes: number
}

export interface HousekeepingResult {
  images_deleted: number
  images_reclaimed_bytes: number
  build_cache_reclaimed_bytes: number
  volumes_deleted: number
  volumes_reclaimed_bytes: number
  orphans_removed: DriftItem[]
  redeployed?: DriftItem[]
  errors?: string[]
}

export interface JoinCommand {
  node: string
  image: string
  control_url: string
  /** @deprecated The plain-Docker form; the console shows script_command. */
  command: string
  script_command: string
  token_hint: string
  /** @deprecated The plain-Docker form; the console shows script_upgrade_command. */
  upgrade_command: string
  /** Replaces the running agent in place, reusing its token and rolling back on failure. */
  script_upgrade_command: string
  upgrade_hint: string
  /** The oldest agent this control plane supports, so the console need not hardcode it twice. */
  agent_min_version: string
}

export type ServerAccessMode = 'socket' | 'agent' | 'api'

export interface CreateNodePayload {
  /** The URL-safe handle is derived from it at creation and is not settable. */
  display_name: string
  address?: string
  connectivity: ServerConnectivity
  access_mode?: ServerAccessMode
  docker_endpoint?: string
  tls_ca_cert?: string
  tls_cert?: string
  tls_key?: string
  // Required by the API on a reachability change, which may briefly interrupt the node's workloads.
  acknowledge?: boolean
}

// NodeWorkloads is the blast radius of a connectivity change on a node.
export interface NodeWorkloads {
  apps: number
  databases: number
}

export interface NodeCreated {
  node: Server
  token: string
}

// Admin policy (enabled, shared) is per device; UUID/model/memory are read-only hardware facts.
export interface GPUDevice {
  id: number
  server_id: number
  uuid: string
  index: number
  vendor: string
  model: string
  memory_mb: number
  enabled: boolean
  shared: boolean
  missing: boolean
  last_seen_at?: string | null
  utilization_pct?: number | null
  memory_used_mb?: number | null
  sampled_at?: string | null
}

export interface GPUHolder {
  app_id: number
  app_name: string
  workspace_id: number
  job?: boolean
}

export interface GPUDeviceView extends GPUDevice {
  holders: GPUHolder[]
}

export interface ProxyIsolationBlocker {
  kind: 'app' | 'database'
  id: number
  name: string
  workspace_id: number
  workspace: string
  reason: string
}

export interface ProxyIsolation {
  enabled: boolean
  /** The node follows its cluster and cannot be turned off alone. */
  cluster_enabled: boolean
  state: 'off' | 'applied' | 'waiting' | 'open' | 'failed' | 'unsupported' | 'unknown'
  reason?: string
  dropped: number
  checked_at?: string
  blockers: ProxyIsolationBlocker[]
}

export interface NodeGPUList {
  enabled: boolean          // platform GPU support on (MIABI_GPU_ENABLED)
  toolkit_present: boolean  // nvidia runtime registered, or a probe already found cards
  nvidia_runtime: boolean
  holders_unknown?: boolean
  devices: GPUDeviceView[]
}

export const nodesApi = {
  list: () => api.get<ApiResponse<Server[]>>('/admin/nodes'),
  // Workspace-accessible placement list (any authenticated user).
  create: (payload: CreateNodePayload) =>
    api.post<ApiResponse<NodeCreated>>('/admin/nodes', payload),
  update: (id: number, payload: CreateNodePayload) =>
    api.put<ApiResponse<Server>>(`/admin/nodes/${id}`, payload),
  // An empty pool takes the node out of its pool.
  setPool: (id: number, pool: string) => api.put<ApiResponse<Server>>(`/admin/nodes/${id}/pool`, { pool }),
  workloads: (id: number) =>
    api.get<ApiResponse<NodeWorkloads>>(`/admin/nodes/${id}/workloads`),

  // GPUs: inventory + admin device policy.
  gpus: (id: number) => api.get<ApiResponse<NodeGPUList>>(`/admin/nodes/${id}/gpus`),
  updateGpu: (id: number, gpuID: number, payload: { enabled?: boolean; shared?: boolean }) =>
    api.patch<ApiResponse<GPUDevice>>(`/admin/nodes/${id}/gpus/${gpuID}`, payload),
  rescanGpus: (id: number) => api.post<ApiResponse<NodeGPUList>>(`/admin/nodes/${id}/gpus/rescan`),
  regenerateToken: (id: number) =>
    api.post<ApiResponse<{ token: string }>>(`/admin/nodes/${id}/token`),
  joinCommand: (id: number) =>
    api.get<ApiResponse<JoinCommand>>(`/admin/nodes/${id}/join-command`),
  cordon: (id: number) =>
    api.post<ApiResponse<{ message: string }>>(`/admin/nodes/${id}/cordon`),
  uncordon: (id: number) =>
    api.post<ApiResponse<{ message: string }>>(`/admin/nodes/${id}/uncordon`),
  drain: (id: number) =>
    api.post<ApiResponse<{ message: string }>>(`/admin/nodes/${id}/drain`),
  setSchedulable: (id: number, schedulable: boolean) =>
    api.put<ApiResponse<Server>>(`/admin/nodes/${id}/schedulable`, { schedulable }),
  proxyIsolation: (id: number) =>
    api.get<ApiResponse<ProxyIsolation>>(`/admin/nodes/${id}/proxy-isolation`),
  setProxyIsolation: (id: number, enabled: boolean) =>
    api.put<ApiResponse<ProxyIsolation>>(`/admin/nodes/${id}/proxy-isolation`, { enabled }),
  remove: (id: number) =>
    api.delete<ApiResponse<{ message: string }>>(`/admin/nodes/${id}`),
  // Single dashboard request: engine info + volume/network counts.
  stats: (id: number) => api.get<ApiResponse<NodeStats>>(`/admin/nodes/${id}/stats`),
  hostMetrics: (id: number) => api.get<ApiResponse<NodeHostMetrics>>(`/admin/nodes/${id}/host-metrics`),

  // Per-node Docker resources.
  containers: (id: number, all = true) => api.get<ApiResponse<Container[]>>(`/admin/nodes/${id}/containers?all=${all}`),
  containersStats: (id: number) => api.get<ApiResponse<ContainerStat[]>>(`/admin/nodes/${id}/container-stats`),
  ports: (id: number) => api.get<ApiResponse<NodePortUsage[]>>(`/admin/nodes/${id}/ports`),
  inspectContainer: (id: number, cid: string) => api.get<ApiResponse<Container>>(`/admin/nodes/${id}/containers/${cid}`),
  stopContainer: (id: number, cid: string) => api.post<ApiResponse<{ message: string }>>(`/admin/nodes/${id}/containers/${cid}/stop`),
  restartContainer: (id: number, cid: string) => api.post<ApiResponse<{ message: string }>>(`/admin/nodes/${id}/containers/${cid}/restart`),
  removeContainer: (id: number, cid: string) => api.delete<ApiResponse<{ message: string }>>(`/admin/nodes/${id}/containers/${cid}?force=true`),
  pullImage: (id: number, ref: string) => api.post<ApiResponse<{ message: string }>>(`/admin/nodes/${id}/images/pull`, { ref }),
  volumes: (id: number) => api.get<ApiResponse<DockerVolume[]>>(`/admin/nodes/${id}/volumes`),
  createVolume: (id: number, name: string) => api.post<ApiResponse<DockerVolume>>(`/admin/nodes/${id}/volumes`, { name }),
  removeVolume: (id: number, name: string) => api.delete<ApiResponse<{ message: string }>>(`/admin/nodes/${id}/volumes/${encodeURIComponent(name)}?force=true`),
  networks: (id: number) => api.get<ApiResponse<DockerNetwork[]>>(`/admin/nodes/${id}/networks`),
  createNetwork: (id: number, name: string, driver = 'bridge') => api.post<ApiResponse<{ message: string }>>(`/admin/nodes/${id}/networks`, { name, driver }),
  removeNetwork: (id: number, name: string) => api.delete<ApiResponse<{ message: string }>>(`/admin/nodes/${id}/networks/${encodeURIComponent(name)}`),

  // Import existing (unmanaged) Docker resources.
  importable: (id: number) => api.get<ApiResponse<ImportableResources>>(`/admin/nodes/${id}/importable`),
  import: (id: number, payload: ImportPayload) => api.post<ApiResponse<ImportResult>>(`/admin/nodes/${id}/import`, payload),
  containerLogsUrl: (id: number, cid: string, tail = '200') => sseUrl(`/admin/nodes/${id}/containers/${cid}/logs?follow=true&tail=${tail}`),
  containerStatsUrl: (id: number, cid: string) => sseUrl(`/admin/nodes/${id}/containers/${cid}/stats`),

  // Housekeeping: reclaim disk + reconcile drift (dry-run first).
  housekeeping: (id: number) => api.get<ApiResponse<HousekeepingReport>>(`/admin/nodes/${id}/housekeeping`),
  housekeepingPlan: (id: number, sel: HousekeepingSelection) =>
    api.post<ApiResponse<HousekeepingPlan>>(`/admin/nodes/${id}/housekeeping/plan`, sel),
  housekeepingApply: (id: number, sel: HousekeepingSelection) =>
    api.post<ApiResponse<HousekeepingResult>>(`/admin/nodes/${id}/housekeeping/apply`, sel),

  // Edge gateway.
  gateway: (id: number) => api.get<ApiResponse<GatewayStatus>>(`/admin/nodes/${id}/gateway`),
  deployGateway: (id: number) => api.post<ApiResponse<{ message: string }>>(`/admin/nodes/${id}/gateway/deploy`),
  updateGateway: (id: number) => api.post<ApiResponse<GatewayUpdateProgress>>(`/admin/nodes/${id}/gateway/update`),
  // One stream for every node: the list watches all, a detail page filters by id.
  statusEventsUrl: () => sseUrl('/admin/nodes/events'),
  gatewayEventsUrl: (id: number) => sseUrl(`/admin/nodes/${id}/gateway/events`),
  gatewayCandidates: (id: number) => api.get<ApiResponse<GatewayCandidate[]>>(`/admin/nodes/${id}/gateway/candidates`),
  importGateway: (id: number, container?: string) => api.post<ApiResponse<GatewayStatus>>(`/admin/nodes/${id}/gateway/import`, { container: container ?? '' }),
  teardownGateway: (id: number) => api.post<ApiResponse<{ message: string }>>(`/admin/nodes/${id}/gateway/teardown`),
  gatewayLogsUrl: (id: number, tail = '200') => sseUrl(`/admin/nodes/${id}/gateway/logs?follow=true&tail=${tail}`),
  gatewayConfig: (id: number) => api.get<ApiResponse<NodeGatewayConfig>>(`/admin/nodes/${id}/gateway/config`),
  updateGatewayConfig: (id: number, config: string) =>
    api.put<ApiResponse<NodeGatewayConfig>>(`/admin/nodes/${id}/gateway/config`, { config }),
  updateGatewayImage: (id: number, image: string) =>
    api.put<ApiResponse<GatewayStatus>>(`/admin/nodes/${id}/gateway/image`, { image }),
}
