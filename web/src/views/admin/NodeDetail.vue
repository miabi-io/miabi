<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import DedicatedBadge from '@/components/DedicatedBadge.vue'
import PodmanBadge from '@/components/PodmanBadge.vue'
import { onMounted, onBeforeUnmount, ref, computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useNotificationStore } from '@/stores/notification'
import { nodesApi, type CreateNodePayload, type NodeWorkloads, type NodeGPUList, type GPUDevice, type NodeStatusEvent } from '@/api/nodes'
import { useNodeStatusStream } from './useNodeStatusStream'
import { clusterApi } from '@/api/cluster'
import { adminApi } from '@/api/admin'
import { engineBelow, MIN_ENGINE_VERSION, MIN_PODMAN_VERSION } from '@/utils/engineVersion'
import { ACCESS_MODES, CONNECTIVITY_TYPES, MIN_AGENT_VERSION, nodeOptionDescription } from '@/constants/node'
import type { Server, NodeStats, NodeHostMetrics, GatewayStatus, GatewayCandidate, GatewayUpdateProgress, StatsSample, Container, ContainerStat, DockerVolume, DockerNetwork, NodePortUsage, ClusterMember, SwarmTask, StorageClass } from '@/api/types'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import NodeIsolationCard from '@/components/NodeIsolationCard.vue'
import FieldInfo from '@/components/FieldInfo.vue'
import { copyText } from '@/utils/clipboard'
import AppModal from '@/components/AppModal.vue'

// An imported gateway keeps its original container name (gateway.container); use that for stats.
const GATEWAY_CONTAINER = 'mb-node-gateway'

const route = useRoute()
const { t } = useI18n()
const router = useRouter()
const notify = useNotificationStore()
const id = Number(route.params.id)

const node = ref<Server | null>(null)
const stats = ref<NodeStats | null>(null)
const gateway = ref<GatewayStatus | null>(null)
const gwBusy = ref(false)
const gwStats = ref<StatsSample | null>(null)
const loading = ref(false)
const offline = ref(false)

// --- Live gateway container stats (CPU/mem/net) ---
let statsES: EventSource | null = null
function stopGatewayStats() {
  statsES?.close()
  statsES = null
  gwStats.value = null
}
function startGatewayStats() {
  stopGatewayStats()
  // Use the tracked container name (imported gateways are not mb-node-gateway).
  const cid = gateway.value?.container || GATEWAY_CONTAINER
  statsES = new EventSource(nodesApi.containerStatsUrl(id, cid))
  statsES.onmessage = (ev) => {
    try { gwStats.value = JSON.parse(ev.data) as StatsSample } catch { /* ignore */ }
  }
  statsES.onerror = () => stopGatewayStats()
}
// Restart when the tracked container name changes, e.g. after an import.
watch(() => [gateway.value?.running, gateway.value?.container], ([running]) => {
  if (running) startGatewayStats()
  else stopGatewayStats()
})
onBeforeUnmount(stopGatewayStats)
onBeforeUnmount(stopGatewayEvents)

const connected = computed(() => !!node.value && (node.value.is_local || !!node.value.agent_connected))
const isEdge = computed(() => node.value?.connectivity === 'edge-gateway')

const pool = computed(() => node.value?.labels?.['miabi.pool'] ?? '')
const showPool = ref(false)
const poolForm = ref('')
const poolSaving = ref(false)
function openPool() {
  poolForm.value = pool.value
  showPool.value = true
}
async function savePool() {
  const name = poolForm.value.trim()
  poolSaving.value = true
  try {
    node.value = (await nodesApi.setPool(id, name)).data.data
    showPool.value = false
    notify.success(name ? `Node is now in the ${name} pool` : 'Node removed from its pool')
  } catch (e) {
    notify.apiError(e)
  } finally {
    poolSaving.value = false
  }
}

// Manager page only, since the manager is the swarm's source of truth; includes unmanaged members.
const clusterMembers = ref<ClusterMember[]>([])
async function loadClusterMembers() {
  const clusterId = node.value?.cluster_id
  if (!clusterId) {
    clusterMembers.value = []
    return
  }
  try {
    clusterMembers.value = (await clusterApi.members(clusterId)).data.data ?? []
  } catch { clusterMembers.value = [] }
}

// --- Header/overview helpers ---
const roleLabel = computed(() => node.value?.role || (node.value?.is_local ? 'manager' : 'node'))
const statusLabel = computed(() =>
  node.value?.is_local ? 'Manager node' : node.value?.agent_connected ? 'Online' : 'Offline',
)
const accessModeLabel = computed(() => {
  const m = node.value?.access_mode
  return m === 'api' ? 'Docker API' : m === 'socket' ? 'Local socket' : 'Agent'
})
const containerPct = computed(() => {
  const s = stats.value
  if (!s || !s.containers) return 0
  return Math.round((s.containers_running / s.containers) * 100)
})
function fmtDateTime(s?: string | null): string {
  return s ? new Date(s).toLocaleString() : '—'
}

// The Raft leader is also a manager, so role and leadership stay separate facts.
function memberRole(m: ClusterMember): string {
  return m.role || 'worker'
}
function memberRoleClass(m: ClusterMember): string {
  return m.role === 'manager' ? 'badge-info' : 'badge-muted'
}
function memberStateClass(m: ClusterMember): string {
  return m.state === 'ready' ? 'badge-success badge-dot' : 'badge-warning'
}
// Swarm reports capacity in nano-CPUs (1e9 == one core).
function fmtCores(nanoCPUs?: number): string {
  if (!nanoCPUs) return '—'
  const cores = nanoCPUs / 1e9
  return `${Number.isInteger(cores) ? cores : cores.toFixed(1)} vCPU`
}
// Without a Miabi agent there is no Docker connection, so apps there have no metrics, stats or shell.
const unmanagedMembers = computed(() => clusterMembers.value.filter((m) => !m.managed).length)

// Without drain, Swarm keeps scheduling onto a host about to disappear.
const availBusy = ref('')
// Drain evicts tasks, so it is confirmed; active/pause apply immediately.
const pendingDrain = ref<ClusterMember | null>(null)
function onAvailabilityChange(m: ClusterMember, e: Event) {
  const v = (e.target as HTMLSelectElement).value
  if (v === 'drain') {
    pendingDrain.value = m
    void loadClusterMembers() // put the select back until the drain is confirmed
    return
  }
  if (v === 'active' || v === 'pause') void setAvailability(m, v)
}
async function confirmDrain() {
  const m = pendingDrain.value
  pendingDrain.value = null
  if (m) await setAvailability(m, 'drain')
}
async function setAvailability(m: ClusterMember, availability: 'active' | 'pause' | 'drain') {
  availBusy.value = m.id
  try {
    await clusterApi.setAvailability(node.value?.cluster_id ?? 0, m.id, availability)
    notify.success(`${m.hostname || 'Node'} set to ${availability}`)
    await loadClusterMembers()
  } catch (e) {
    notify.apiError(e, 'Failed to change availability')
  } finally {
    availBusy.value = ''
  }
}

// Only the manager can enumerate them, so this is the only view of an unmanaged member's workload.
const nodeTasks = ref<SwarmTask[]>([])
const tasksLoading = ref(false)
// This Miabi node's swarm id, resolved from the membership list.
const swarmNodeID = computed(() => clusterMembers.value.find((m) => m.managed && m.server_id === node.value?.id)?.id ?? '')
async function loadNodeTasks() {
  if (!swarmNodeID.value) { nodeTasks.value = []; return }
  tasksLoading.value = true
  try {
    nodeTasks.value = (await clusterApi.nodeTasks(node.value?.cluster_id ?? 0, swarmNodeID.value)).data.data ?? []
  } catch {
    nodeTasks.value = []
  } finally {
    tasksLoading.value = false
  }
}
function taskStateClass(t: SwarmTask): string {
  if (t.state === 'running') return 'badge-success badge-dot'
  if (t.state === 'failed' || t.state === 'rejected') return 'badge-danger'
  return 'badge-muted'
}

async function load() {
  loading.value = true
  offline.value = false
  try {
    const list = (await nodesApi.list()).data.data ?? []
    node.value = list.find((n) => n.id === id) ?? null
    nodeClusters.value = new Map(list.map((n) => [n.id, n.cluster_id ?? 0]))
    if (!node.value) {
      notify.error(t('notify.common.nodeNotFound'))
      return
    }
    // Every node needs its own swarm id from the manager to list the tasks placed on it.
    await loadClusterMembers()
    await loadNodeTasks()
    await loadStorageClasses()
    if (connected.value) {
      try {
        stats.value = (await nodesApi.stats(id)).data.data
        await loadResources()
        await loadGpus()
        startStatsPolling()
      } catch {
        offline.value = true
      }
      if (isEdge.value) {
        await loadGateway()
        gwUpdate.value = gateway.value?.update ?? null
        startGatewayEvents()
      }
    } else {
      offline.value = true
    }
  } catch (e) {
    notify.apiError(e)
  } finally {
    loading.value = false
  }
}

// A node offline at page open has no data loaded, so coming online reloads it rather than just flipping the badge.
function applyStatus(e: NodeStatusEvent) {
  if (e.id !== id || !node.value) return
  const was = connected.value
  node.value.agent_connected = e.online
  node.value.status = e.status as Server['status']
  if (e.agent_version) node.value.agent_version = e.agent_version
  if (e.last_seen_at) node.value.last_seen_at = e.last_seen_at
  // An agent upgrade IS a reconnect, so this is what clears the badge once one lands.
  node.value.agent_state = e.agent_state
  node.value.agent_latest_version = e.agent_latest_version
  node.value.agent_update_security = e.agent_update_security
  if (e.online && !was) { load(); return }
  if (!e.online && was) {
    offline.value = true
    stopStatsPolling()
  }
}

const { streaming, open: openStatusStream } = useNodeStatusStream(applyStatus)

onMounted(() => { load(); openStatusStream() })

// --- GPUs ---
const gpuInfo = ref<NodeGPUList | null>(null)
const gpuBusy = ref<number | null>(null) // device id with an action in flight
const gpuRescanning = ref(false)

async function loadGpus() {
  try {
    gpuInfo.value = (await nodesApi.gpus(id)).data.data
  } catch {
    gpuInfo.value = null
  }
}
async function setGpu(dev: GPUDevice, patch: { enabled?: boolean; shared?: boolean }) {
  gpuBusy.value = dev.id
  try {
    const updated = (await nodesApi.updateGpu(id, dev.id, patch)).data.data
    if (gpuInfo.value) {
      gpuInfo.value.devices = gpuInfo.value.devices.map((d) => (d.id === updated.id ? { ...d, ...updated } : d))
    }
  } catch (e) {
    notify.apiError(e)
  } finally {
    gpuBusy.value = null
  }
}
function gpuMemory(dev: GPUDevice): string {
  if (!dev.memory_mb) return '—'
  if (dev.memory_used_mb == null) return `${dev.memory_mb} MiB`
  return `${dev.memory_used_mb} / ${dev.memory_mb} MiB`
}

async function rescanGpus() {
  gpuRescanning.value = true
  try {
    gpuInfo.value = (await nodesApi.rescanGpus(id)).data.data
    notify.success('GPU rescan complete')
  } catch (e) {
    notify.apiError(e)
  } finally {
    gpuRescanning.value = false
  }
}

// --- Docker resources (containers / volumes / networks) ---
const containers = ref<Container[]>([])
const volumes = ref<DockerVolume[]>([])
const networks = ref<DockerNetwork[]>([])
const nodePorts = ref<NodePortUsage[]>([])
const cstats = ref<Record<string, ContainerStat>>({})
const netRate = ref<Record<string, number>>({}) // bytes/s per container id
const statsUpdatedAt = ref<number>(0)
const cbusy = ref('') // container id with an action in flight
const showAllContainers = ref(true)
let prevNet: Record<string, { bytes: number; t: number }> = {}
let statsTimer: number | undefined

async function loadResources() {
  const [conts, vols, nets, ports] = await Promise.all([
    nodesApi.containers(id, showAllContainers.value),
    nodesApi.volumes(id),
    nodesApi.networks(id),
    nodesApi.ports(id),
  ])
  containers.value = conts.data.data ?? []
  volumes.value = vols.data.data ?? []
  networks.value = nets.data.data ?? []
  nodePorts.value = ports.data.data ?? []
}

function startStatsPolling() {
  stopStatsPolling()
  pollStats()
  statsTimer = window.setInterval(pollStats, 4000)
}
function stopStatsPolling() {
  if (statsTimer) { clearInterval(statsTimer); statsTimer = undefined }
}
async function pollStats() {
  try {
    const list = (await nodesApi.containersStats(id)).data.data ?? []
    const now = Date.now()
    const map: Record<string, ContainerStat> = {}
    const rate: Record<string, number> = {}
    for (const s of list) {
      map[s.id] = s
      const total = (s.network_rx_bytes || 0) + (s.network_tx_bytes || 0)
      const prev = prevNet[s.id]
      if (prev && now > prev.t) rate[s.id] = Math.max(0, (total - prev.bytes) / ((now - prev.t) / 1000))
      prevNet[s.id] = { bytes: total, t: now }
    }
    cstats.value = map
    netRate.value = rate
    statsUpdatedAt.value = now
  } catch { /* node may have gone offline */ }
  // Real host metrics; leaves the container-aggregate fallback in place when unavailable.
  try {
    hostMetrics.value = (await nodesApi.hostMetrics(id)).data.data
  } catch { /* host metrics unavailable */ }
}
onBeforeUnmount(stopStatsPolling)

// Container actions
async function containerAction(c: Container, fn: 'stopContainer' | 'restartContainer', label: string) {
  cbusy.value = c.id
  try {
    await nodesApi[fn](id, c.id)
    notify.success(label)
    await loadResources()
  } catch (e) { notify.apiError(e) } finally { cbusy.value = '' }
}
const toRemoveContainer = ref<Container | null>(null)
async function removeContainer() {
  if (!toRemoveContainer.value) return
  cbusy.value = toRemoveContainer.value.id
  try {
    await nodesApi.removeContainer(id, toRemoveContainer.value.id)
    notify.success('Container removed')
    toRemoveContainer.value = null
    await loadResources()
  } catch (e) { notify.apiError(e) } finally { cbusy.value = '' }
}

// Volume actions
const newVolume = ref('')
async function createVolume() {
  if (!newVolume.value.trim()) return
  try {
    await nodesApi.createVolume(id, newVolume.value.trim())
    newVolume.value = ''
    notify.success('Volume created')
    await loadResources()
  } catch (e) { notify.apiError(e) }
}
async function removeVolume(v: DockerVolume) {
  try {
    await nodesApi.removeVolume(id, v.name)
    notify.success('Volume removed')
    await loadResources()
  } catch (e) { notify.apiError(e) }
}

// Network actions
const newNetwork = ref('')
async function createNetwork() {
  if (!newNetwork.value.trim()) return
  try {
    await nodesApi.createNetwork(id, newNetwork.value.trim())
    newNetwork.value = ''
    notify.success('Network created')
    await loadResources()
  } catch (e) { notify.apiError(e) }
}
async function removeNetwork(n: DockerNetwork) {
  try {
    await nodesApi.removeNetwork(id, n.name)
    notify.success('Network removed')
    await loadResources()
  } catch (e) { notify.apiError(e) }
}

const selfStat = computed(() =>
  stats.value?.self_container ? cstats.value[stats.value.self_container.id] : undefined,
)

// available is false only when the node could not be read or sampled.
const hostMetrics = ref<NodeHostMetrics | null>(null)

// cpu_percent is Docker-CLI style (100% = one core), so divide the sum by the core count.
const nodeUsage = computed(() => {
  const list = Object.values(cstats.value)
  if (!list.length || !stats.value) return null
  let cpu = 0
  let mem = 0
  for (const s of list) {
    cpu += s.cpu_percent || 0
    mem += s.memory_usage_bytes || 0
  }
  const cores = stats.value.cpus || 0
  const memTotal = stats.value.mem_total || 0
  return {
    containers: list.length,
    cpuCores: cpu / 100,
    cpuPercent: cores > 0 ? Math.min(100, cpu / cores) : Math.min(100, cpu),
    memUsed: mem,
    memPercent: memTotal > 0 ? Math.min(100, (mem / memTotal) * 100) : 0,
  }
})

// A containerised node reports its physical host, which must not be read as the node's own usage.
function hostUsageNote(h: NodeHostMetrics): string {
  if (h.physical_host) return 'Physical host this node runs on'
  if (h.source === 'agent') return `Reported by the node agent, ${formatAge(h.age_seconds ?? 0)}`
  if (h.source === 'sampled' || h.sampled) return 'Sampled on the node (up to 1 min old)'
  return 'Real host usage'
}

function formatAge(seconds: number): string {
  if (seconds < 1) return 'just now'
  if (seconds < 60) return `${seconds}s ago`
  return `${Math.floor(seconds / 60)}m ago`
}

const usage = computed(() => {
  const h = hostMetrics.value
  if (h?.available) {
    return {
      source: 'host' as const,
      cpuPercent: Math.min(100, h.cpu_percent),
      memUsed: h.mem_used_bytes,
      memTotal: h.mem_total_bytes,
      memPercent: Math.min(100, h.mem_percent),
      cpuSub: hostUsageNote(h),
      memSub: hostUsageNote(h),
    }
  }
  const n = nodeUsage.value
  if (n && stats.value) {
    return {
      source: 'containers' as const,
      cpuPercent: n.cpuPercent,
      memUsed: n.memUsed,
      memTotal: stats.value.mem_total || 0,
      memPercent: n.memPercent,
      cpuSub: n.cpuCores.toFixed(2) + ' of ' + stats.value.cpus + ' cores · ' + n.containers + ' containers',
      memSub: n.memPercent.toFixed(0) + '% across ' + n.containers + ' containers',
    }
  }
  return null
})

const storage = computed(() => {
  const total = node.value?.storage_bytes ?? 0
  if (total <= 0) return null
  const free = Math.min(total, node.value?.storage_free_bytes ?? 0)
  const used = total - free
  return { total, free, used, percent: (used / total) * 100 }
})

// A class's cluster_id is not reliably set, so the owning node's cluster is used instead.
const storageClasses = ref<StorageClass[]>([])
const nodeClusters = ref(new Map<number, number>())
const nodeStorageClasses = computed(() => {
  const n = node.value
  if (!n) return []
  return storageClasses.value.filter((c) =>
    !c.builtin && (c.server_id === n.id || (c.shared && nodeClusters.value.get(c.server_id) === (n.cluster_id ?? 0))),
  )
})

async function loadStorageClasses() {
  try {
    storageClasses.value = (await adminApi.listStorageClasses()).data.data ?? []
  } catch {
    storageClasses.value = []
  }
}

function classUsedPercent(c: StorageClass): number | null {
  if (!c.capacity_bytes) return null
  const free = Math.min(c.capacity_bytes, c.available_bytes ?? 0)
  return ((c.capacity_bytes - free) / c.capacity_bytes) * 100
}

// Helpers
function cname(c: Container) { return ((c.names && c.names[0]) || c.id).replace(/^\//, '') }
// Mirrors internal/docker/labels.go; the prefix is reverse-DNS `io.miabi.`, not `miabi.`.
const LABEL_PREFIX = 'io.miabi.'
const LABEL_ROLE = 'io.miabi.role'
const LABEL_PART_OF = 'io.miabi.part-of'
const LABEL_PROTECTED = 'io.miabi.protected'
const LABEL_MANAGED_BY = 'io.miabi.managed-by'

function isManaged(labels?: Record<string, string>) {
  return Object.keys(labels ?? {}).some((k) => k.startsWith(LABEL_PREFIX))
}

// Part of Miabi's own stack, rather than something Miabi merely created.
function isPlatform(labels?: Record<string, string>) {
  return labels?.[LABEL_PART_OF] === 'miabi'
}

// The server refuses stop/restart/remove on these with a 409, so gate the buttons up front.
function isProtected(labels?: Record<string, string>) {
  return labels?.[LABEL_PROTECTED] === 'true'
}

const PLATFORM_ROLE_NAMES: Record<string, string> = {
  'control-plane': 'Miabi control plane',
  'platform-db': "Miabi's database",
  'platform-cache': "Miabi's Redis",
  gateway: 'Miabi gateway',
  agent: 'Miabi agent',
  registry: 'built-in registry',
  'node-gateway': "this node's edge gateway",
  'node-gateway-redis': "the edge gateway's Redis",
}

function lockReason(labels?: Record<string, string>): string {
  if (isProtected(labels)) {
    const what = PLATFORM_ROLE_NAMES[labels?.[LABEL_ROLE] ?? ''] ?? 'part of the Miabi platform'
    return labels?.[LABEL_MANAGED_BY] === 'compose'
      ? `This is the ${what}. Manage it with Docker Compose in your Miabi install directory.`
      : `This is the ${what} and is managed from its own page.`
  }
  if (isManaged(labels)) return 'Managed by Miabi — remove it from its app or database instead.'
  return ''
}
function fmtPorts(c: Container): string {
  const ps = (c.ports || []).filter((p) => p.public_port).map((p) => p.public_port)
  return ps.length ? Array.from(new Set(ps)).join(', ') : '—'
}
function rate(c: Container): string {
  const r = netRate.value[c.id]
  return r === undefined ? '—' : fmtSize(r) + '/s'
}
function healthClass(h?: string): string {
  if (h === 'healthy') return 'badge-success badge-dot'
  if (h === 'unhealthy') return 'badge-danger badge-dot'
  if (h === 'starting') return 'badge-warning badge-dot'
  return 'badge-neutral'
}

async function loadGateway() {
  try {
    gateway.value = (await nodesApi.gateway(id)).data.data
  } catch { /* offline */ }
}

async function deployGateway() {
  gwBusy.value = true
  try {
    await nodesApi.deployGateway(id)
    notify.success('Gateway installed')
    await loadGateway()
  } catch (e) { notify.apiError(e) } finally { gwBusy.value = false }
}

// The gateway is the node's single ingress, so a new image is validated as a throwaway container before promotion.
const gwUpdate = ref<GatewayUpdateProgress | null>(null)

// A shared key and this node's own key are different guarantees, so the tooltip spells it out.
const configEncryptionTitle = computed(() => {
  if (!gateway.value?.config_encrypted) {
    return 'Middleware rules and inline TLS material are served to this gateway in plain text. Set GOMA_CONFIG_ENCRYPTION_KEY on the control plane to encrypt them.'
  }
  if (gateway.value.config_key_scope === 'shared') {
    return 'Encrypted with the central passphrase, which every gateway sharing it can read. Gateways Miabi deploys get a key of their own instead; this one keeps the shared key because Miabi does not manage its environment.'
  }
  if (gateway.value.config_key_scope === 'cluster') {
    return `Encrypted with the ${gateway.value.provider_cluster} location's key. Only that location's gateways can read this config.`
  }
  return "Encrypted with this node's own key, derived per node — no other gateway can read this config."
})
const GW_PHASE_LABELS: Record<string, string> = {
  queued: 'Queued',
  pulling: 'Pulling new image',
  testing: 'Starting test container',
  observing: 'Observing test container',
  promoting: 'Promoting to live',
  verifying: 'Verifying',
  done: 'Done',
}
const GW_UPDATE_STEPS = ['pulling', 'testing', 'observing', 'promoting', 'verifying']
const gwUpdating = computed(() => {
  const p = gwUpdate.value?.phase
  return !!p && p !== 'done' && p !== 'failed'
})
function gwPhaseLabel(phase: string): string {
  return GW_PHASE_LABELS[phase] ?? phase
}
function gwPhaseState(phase: string): 'done' | 'current' | 'todo' {
  const cur = gwUpdate.value?.phase ?? ''
  if (cur === 'done') return 'done'
  const ci = GW_UPDATE_STEPS.indexOf(cur)
  const pi = GW_UPDATE_STEPS.indexOf(phase)
  if (ci < 0 || pi < 0) return 'todo'
  if (pi < ci) return 'done'
  return pi === ci ? 'current' : 'todo'
}

let gwUpdateNotified = false
let gwEventsES: EventSource | null = null
function stopGatewayEvents() {
  gwEventsES?.close()
  gwEventsES = null
}
function applyGatewayUpdate(u: GatewayUpdateProgress | null) {
  gwUpdate.value = u
  if (gateway.value) gateway.value.update = u ?? undefined
  if (u?.phase === 'failed' && !gwUpdateNotified) {
    gwUpdateNotified = true
    notify.error(t('notify.nodeDetail.gatewayUpdateFailed', { error: u.error ?? 'unknown error' }))
    void loadGateway()
  } else if (u?.phase === 'done' && !gwUpdateNotified) {
    gwUpdateNotified = true
    notify.success('Gateway updated')
    void loadGateway()
  }
}
function startGatewayEvents() {
  stopGatewayEvents()
  gwEventsES = new EventSource(nodesApi.gatewayEventsUrl(id))
  gwEventsES.onmessage = (ev) => {
    try {
      const msg = JSON.parse(ev.data) as { type?: string; data?: { update?: GatewayUpdateProgress } }
      if (msg.type === 'status') applyGatewayUpdate(msg.data?.update ?? null)
    } catch { /* ignore */ }
  }
  gwEventsES.onerror = () => { /* keep the last known state; EventSource auto-reconnects */ }
}
async function updateGateway() {
  gwBusy.value = true
  gwUpdateNotified = false
  try {
    gwUpdate.value = (await nodesApi.updateGateway(id)).data.data
    notify.success('Safe update started — testing the new image before promoting')
  } catch (e) { notify.apiError(e) } finally { gwBusy.value = false }
}

// --- Import an existing gateway (adopt a running Goma container) ---
const showImportGw = ref(false)
const gwCandidates = ref<GatewayCandidate[]>([])
const gwCandidate = ref('') // selected container id ('' = auto-detect)
const gwImporting = ref(false)
const gwCandidatesLoading = ref(false)
async function openImportGateway() {
  showImportGw.value = true
  gwCandidate.value = ''
  gwCandidates.value = []
  gwCandidatesLoading.value = true
  try {
    gwCandidates.value = (await nodesApi.gatewayCandidates(id)).data.data ?? []
    if (gwCandidates.value.length === 1) gwCandidate.value = gwCandidates.value[0].id
  } catch (e) { notify.apiError(e) } finally { gwCandidatesLoading.value = false }
}
async function importGateway() {
  gwImporting.value = true
  try {
    await nodesApi.importGateway(id, gwCandidate.value || undefined)
    notify.success('Gateway imported')
    showImportGw.value = false
    await load()
  } catch (e) { notify.apiError(e) } finally { gwImporting.value = false }
}

// --- Gateway image override ---
const gwImage = ref('')
const gwImgSaving = ref(false)
// Keep the input in sync with the stored override as the gateway state loads.
watch(() => gateway.value?.image_override, (v) => { gwImage.value = v ?? '' })
async function saveImage() {
  gwImgSaving.value = true
  try {
    await nodesApi.updateGatewayImage(id, gwImage.value.trim())
    notify.success('Gateway image set — redeploy to apply')
    await loadGateway()
  } catch (e) { notify.apiError(e) } finally { gwImgSaving.value = false }
}

// --- Gateway config editor ---
const showConfig = ref(false)
const cfgText = ref('')
const cfgDefault = ref('')
const cfgSaving = ref(false)
async function openConfig() {
  try {
    const c = (await nodesApi.gatewayConfig(id)).data.data
    cfgText.value = c.config
    cfgDefault.value = c.default
    showConfig.value = true
  } catch (e) { notify.apiError(e) }
}
async function saveConfig() {
  cfgSaving.value = true
  try {
    await nodesApi.updateGatewayConfig(id, cfgText.value)
    notify.success('Gateway config saved — redeploy to apply')
    showConfig.value = false
  } catch (e) { notify.apiError(e) } finally { cfgSaving.value = false }
}

const showTeardown = ref(false)
async function teardownGateway() {
  gwBusy.value = true
  try {
    await nodesApi.teardownGateway(id)
    notify.success('Gateway torn down')
    showTeardown.value = false
    await loadGateway()
  } catch (e) { notify.apiError(e) } finally { gwBusy.value = false }
}

const showDrain = ref(false)
async function drain() {
  showDrain.value = false
  try {
    await nodesApi.drain(id)
    notify.success('Node is draining')
    load()
  } catch (e) {
    notify.apiError(e)
  }
}

async function toggleSchedulable() {
  if (!node.value) return
  try {
    await nodesApi.setSchedulable(id, node.value.schedulable === false)
    load()
  } catch (e) {
    notify.apiError(e)
  }
}

async function toggleCordon() {
  if (!node.value) return
  try {
    const held = node.value.cordoned || node.value.draining
    if (held) await nodesApi.uncordon(id)
    else await nodesApi.cordon(id)
    notify.success(held ? 'Node uncordoned' : 'Node cordoned')
    load()
  } catch (e) {
    notify.apiError(e)
  }
}

const regenToken = ref<string | null>(null)
// The join command carrying the new token, so the operator can re-run the agent with it.
const regenCommand = ref<string | null>(null)
async function regenerate() {
  try {
    const token = (await nodesApi.regenerateToken(id)).data.data.token
    regenToken.value = token
    regenCommand.value = null
    const c = (await nodesApi.joinCommand(id)).data.data
    regenCommand.value = c.script_command.replace('<JOIN_TOKEN>', token)
  } catch (e) {
    notify.apiError(e)
  }
}

// --- Edit node ---
const showEdit = ref(false)
const editSaving = ref(false)
const editForm = ref<CreateNodePayload>({
  display_name: '', address: '', connectivity: 'edge-gateway', access_mode: 'agent',
  docker_endpoint: '', tls_ca_cert: '', tls_cert: '', tls_key: '',
})
function openEdit() {
  if (!node.value) return
  const n = node.value
  // Reachability fields ride along unchanged and blank credentials mean "keep"; the handle is fixed at creation.
  editForm.value = {
    display_name: n.display_name || n.name, address: n.address || '',
    connectivity: n.connectivity || 'edge-gateway',
    access_mode: n.access_mode || 'agent', docker_endpoint: n.docker_endpoint || '',
    tls_ca_cert: '', tls_cert: '', tls_key: '',
  }
  showEdit.value = true
}
async function submitEdit() {
  if (!editForm.value.display_name.trim()) return
  const mode = editForm.value.access_mode || 'agent'
  if (mode === 'api' && !editForm.value.docker_endpoint?.trim()) {
    notify.error(t('notify.common.aDockerEndpointIsRequired'))
    return
  }
  editSaving.value = true
  const payload: CreateNodePayload = {
    display_name: editForm.value.display_name.trim(),
    address: editForm.value.address?.trim() || undefined,
    connectivity: editForm.value.connectivity,
    access_mode: mode,
    docker_endpoint: editForm.value.docker_endpoint?.trim() || undefined,
    tls_ca_cert: editForm.value.tls_ca_cert || undefined,
    tls_cert: editForm.value.tls_cert || undefined,
    tls_key: editForm.value.tls_key || undefined,
  }
  try {
    await nodesApi.update(id, payload)
    notify.success('Node updated')
    showEdit.value = false
    load()
  } catch (e) { notify.apiError(e) } finally { editSaving.value = false }
}

// Split from Edit and acknowledged because a change can briefly interrupt the node's running workloads.
const showConnectivity = ref(false)
const connSaving = ref(false)
const connAck = ref(false)
const connImpact = ref<NodeWorkloads | null>(null)
const connForm = ref<CreateNodePayload>({
  display_name: '', address: '', connectivity: 'edge-gateway',
  access_mode: 'agent', docker_endpoint: '', tls_ca_cert: '', tls_cert: '', tls_key: '',
})
const connEndpointPlaceholder = computed(() => connForm.value.access_mode === 'api' ? 'tcp://10.0.0.10:2376' : '')
const connAccessModeDesc = computed(() => nodeOptionDescription(ACCESS_MODES, connForm.value.access_mode))
const becomesAdditionalGateway = computed(() =>
  !!node.value?.in_swarm && !node.value.is_local && node.value.connectivity === 'cluster' && connForm.value.connectivity === 'edge-gateway',
)
const connConnectivityDesc = computed(() => nodeOptionDescription(CONNECTIVITY_TYPES, connForm.value.connectivity))
const connectivityOptions = computed(() =>
  CONNECTIVITY_TYPES.filter((o) => o.value !== 'cluster' || node.value?.is_local || node.value?.in_swarm || node.value?.connectivity === 'cluster'),
)
async function openConnectivity() {
  if (!node.value) return
  const n = node.value
  connAck.value = false
  // Fetch the blast radius so the warning can name what's at stake.
  connImpact.value = null
  nodesApi.workloads(id).then((r) => { connImpact.value = r.data.data }).catch(() => { connImpact.value = null })
  // Seed every field so the reachability save preserves the node's metadata.
  connForm.value = {
    display_name: n.display_name || n.name, address: n.address || '',
    connectivity: n.connectivity || 'edge-gateway',
    access_mode: n.access_mode || 'agent', docker_endpoint: n.docker_endpoint || '',
    tls_ca_cert: '', tls_cert: '', tls_key: '',
  }
  showConnectivity.value = true
}
async function submitConnectivity() {
  if (!connAck.value) return
  const mode = connForm.value.access_mode || 'agent'
  if (!node.value?.is_local && mode === 'api' && !connForm.value.docker_endpoint?.trim()) {
    notify.error(t('notify.common.aDockerEndpointIsRequired'))
    return
  }
  connSaving.value = true
  const payload: CreateNodePayload = {
    display_name: connForm.value.display_name.trim(),
    address: connForm.value.address?.trim() || undefined,
    connectivity: connForm.value.connectivity,
    access_mode: mode,
    docker_endpoint: connForm.value.docker_endpoint?.trim() || undefined,
    tls_ca_cert: connForm.value.tls_ca_cert || undefined,
    tls_cert: connForm.value.tls_cert || undefined,
    tls_key: connForm.value.tls_key || undefined,
    acknowledge: true,
  }
  try {
    await nodesApi.update(id, payload)
    notify.success('Connectivity updated')
    showConnectivity.value = false
    load()
  } catch (e) { notify.apiError(e) } finally { connSaving.value = false }
}

const joinCmd = ref<{ command: string; hint: string; upgrade: boolean } | null>(null)
async function showJoinCommand(upgrade = false) {
  try {
    const c = (await nodesApi.joinCommand(id)).data.data
    joinCmd.value = upgrade
      ? { command: c.script_upgrade_command, hint: c.upgrade_hint, upgrade: true }
      : { command: c.script_command, hint: c.token_hint, upgrade: false }
  } catch (e) { notify.apiError(e) }
}

const onPodman = computed(() => stats.value?.engine === 'podman')
const engineName = computed(() => (onPodman.value ? 'Podman' : 'Docker'))

// unsupported is decided locally (survives no GitHub access); outdated needs the release check and is only a hint.
const agentBadge = computed(() => {
  const st = node.value?.agent_state
  const to = node.value?.agent_latest_version
  if (st === 'unsupported') {
    return {
      label: `Unsupported — below ${MIN_AGENT_VERSION}`,
      cls: 'badge-danger',
      title: `Miabi supports node agents from ${MIN_AGENT_VERSION}. An older one still connects and deploys, but it does not forward its gateway's request events, so this node contributes nothing to Workspace Analytics.${to ? ` Upgrade to ${to}.` : ''}`,
    }
  }
  if (st === 'outdated' && node.value?.agent_update_security) {
    return {
      label: `Security update to ${to}`,
      cls: 'badge-danger',
      title: 'The newest node agent is a security release. Upgrade soon.',
    }
  }
  if (st === 'outdated') {
    return {
      label: to ? `Update to ${to}` : 'Update available',
      cls: 'badge-info',
      title: 'A newer node agent has been released. Upgrading is not urgent; this one is supported.',
    }
  }
  return null
})

const showDelete = ref(false)
const deleting = ref(false)
async function confirmDelete() {
  deleting.value = true
  try {
    await nodesApi.remove(id)
    notify.success('Node removed')
    router.push('/admin/nodes')
  } catch (e) {
    notify.apiError(e)
  } finally {
    deleting.value = false
  }
}

async function copy(text: string) {
  if (await copyText(text)) notify.success('Copied')
  else notify.error(t('notify.common.copyFailedSelectAndCopy'))
}
function fmtBytes(b?: number) { return b ? (b / 1073741824).toFixed(1) + ' GB' : '—' }
function fmtSize(n?: number): string {
  if (!n || n <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = n, i = 0
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++ }
  return `${v.toFixed(v < 10 && i > 0 ? 1 : 0)} ${units[i]}`
}
function connectivityLabel(): string {
  return isEdge.value ? 'Edge gateway (own TLS)' : 'Cluster gateway'
}
const gwBadge = computed(() => {
  if (!gateway.value?.deployed) return { cls: 'badge-neutral', text: 'not deployed' }
  if (gateway.value.running) return { cls: 'badge-success', text: 'running' }
  return { cls: 'badge-danger', text: 'stopped' }
})
</script>

<template>
  <div>
    <div class="page-header">
      <div>
        <router-link to="/admin/nodes" class="back-link"><span class="mdi mdi-arrow-left"></span> Nodes</router-link>
        <h1>
          {{ node?.display_name || node?.name || 'Node' }}
          <!-- The label is what an admin reads; the handle is what URLs and the agent key on. -->
          <code v-if="node?.name" class="node-handle" title="Name (fixed at creation)">{{ node.name }}</code>
        </h1>
      </div>
      <div v-if="node" class="header-actions">
        <router-link :to="`/admin/nodes/${id}/housekeeping`" class="btn btn-secondary"><span class="mdi mdi-broom"></span> Housekeeping</router-link>
        <button class="btn btn-secondary" @click="openEdit"><span class="mdi mdi-pencil-outline"></span> Edit</button>
        <button class="btn btn-secondary" @click="openConnectivity"><span class="mdi mdi-lan-connect"></span> Change connectivity</button>
        <template v-if="!node.is_local">
          <button v-if="node.access_mode === 'agent'" class="btn btn-secondary" @click="showJoinCommand()"><span class="mdi mdi-console"></span> Join command</button>
          <button class="btn btn-secondary" @click="toggleCordon">{{ node.cordoned || node.draining ? 'Uncordon' : 'Cordon' }}</button>
          <button v-if="!node.draining" class="btn btn-secondary" @click="showDrain = true">Drain</button>
          <button class="btn btn-secondary" @click="regenerate">Regenerate token</button>
          <button class="btn btn-danger" @click="showDelete = true">Remove</button>
        </template>
      </div>
    </div>

    <div v-if="loading && !node" class="card"><div class="card-body"><span class="spinner"></span></div></div>

    <template v-else-if="node">
      <!-- Status hero -->
      <div class="hero card">
        <div class="hero-status">
          <span class="hero-badge" :class="connected ? 'is-up' : 'is-down'">
            <span class="mdi" :class="connected ? 'mdi-check-circle' : 'mdi-alert-circle'"></span>
          </span>
          <div>
            <div class="hero-title">
              {{ statusLabel }}
              <span class="live-chip" :class="{ 'live-chip--off': !streaming }" :title="streaming ? 'Status updates live' : 'Reconnecting — status may lag'">
                <span class="live-dot"></span> {{ streaming ? 'live' : 'reconnecting…' }}
              </span>
            </div>
            <div class="hero-chips">
              <DedicatedBadge :dedicated="node.dedicated" :organization="node.organization_name" :via="node.cluster_name" />
              <span class="chip"><span class="mdi mdi-shield-account-outline"></span> {{ roleLabel }}</span>
              <span class="chip"><span class="mdi mdi-transit-connection-variant"></span> {{ connectivityLabel() }}</span>
              <span v-if="isEdge" class="chip chip-info" :title="node.additional_gateway ? 'An additional gateway for its location: serves the location\'s routes, but orders no certificates' : 'Runs its own Goma gateway, which terminates TLS and serves routes'"><span class="mdi mdi-router-network"></span> {{ node.additional_gateway ? 'additional gateway' : 'gateway' }}</span>
              <button type="button" class="chip" :title="pool ? 'Change the node pool' : 'Put the node in a pool'" @click="openPool">
                <span class="mdi mdi-tag-outline"></span> {{ pool ? `pool: ${pool}` : 'no pool' }}
              </button>
              <span v-if="node.draining" class="chip chip-warn"><span class="mdi mdi-tray-arrow-up"></span> draining</span>
              <span v-else-if="node.cordoned" class="chip chip-warn"><span class="mdi mdi-cancel"></span> cordoned</span>
              <button v-else type="button" class="chip" :class="node.schedulable === false ? 'chip-warn' : 'chip-ok'" :title="node.schedulable === false ? 'Let the scheduler place app replicas here' : 'Keep new app replicas off this node'" @click="toggleSchedulable">
                <span class="mdi" :class="node.schedulable === false ? 'mdi-cancel' : 'mdi-check'"></span> {{ node.schedulable === false ? 'no replicas' : 'takes replicas' }}
              </button>
            </div>
          </div>
        </div>
        <div class="hero-meta">
          <div class="hero-stat">
            <span class="hero-stat-label">
              {{ engineName }}
              <PodmanBadge v-if="onPodman" />
            </span>
            <span class="hero-stat-value">{{ stats?.version || '—' }}</span>
            <span
              v-if="onPodman && engineBelow(stats?.version, MIN_PODMAN_VERSION)"
              class="badge badge-danger engine-warning"
              :title="`Miabi supports Podman ${MIN_PODMAN_VERSION} and newer. Upgrade Podman on this server.`"
            >Upgrade — below {{ MIN_PODMAN_VERSION }}</span>
          </div>
          <div class="hero-stat">
            <span class="hero-stat-label">CPU</span>
            <span class="hero-stat-value">{{ stats ? stats.cpus : '—' }}<small v-if="stats"> cores</small></span>
          </div>
          <div class="hero-stat">
            <span class="hero-stat-label">Memory</span>
            <span class="hero-stat-value">{{ stats ? fmtBytes(stats.mem_total) : '—' }}</span>
          </div>
          <div class="hero-stat">
            <span class="hero-stat-label">Storage</span>
            <span class="hero-stat-value">{{ storage ? fmtBytes(storage.total) : '—' }}</span>
          </div>
          <div class="hero-stat">
            <span class="hero-stat-label">Platform</span>
            <span class="hero-stat-value">{{ stats ? stats.os + '/' + stats.arch : '—' }}</span>
          </div>
        </div>
      </div>

      <!-- Workload -->
      <template v-if="stats">
        <h2 class="section-title">Workload</h2>
        <div class="stats-grid">
          <div class="stat-card">
            <div class="stat-header">
              <span class="stat-label">Containers</span>
              <span class="stat-icon stat-icon-primary"><span class="mdi" :class="onPodman ? 'mdi-cube-outline' : 'mdi-docker'"></span></span>
            </div>
            <div class="stat-value">{{ stats.containers_running }}<span class="stat-total">/{{ stats.containers }}</span></div>
            <div class="usage-bar"><div class="usage-fill" :style="{ width: containerPct + '%' }"></div></div>
            <div class="stat-sub">{{ containerPct }}% running</div>
          </div>
          <div class="stat-card">
            <div class="stat-header">
              <span class="stat-label">Images</span>
              <span class="stat-icon stat-icon-info"><span class="mdi mdi-layers-outline"></span></span>
            </div>
            <div class="stat-value">{{ stats.images }}</div>
          </div>
          <div class="stat-card">
            <div class="stat-header">
              <span class="stat-label">Volumes</span>
              <span class="stat-icon stat-icon-secondary"><span class="mdi mdi-harddisk"></span></span>
            </div>
            <div class="stat-value">{{ stats.volumes }}</div>
          </div>
          <div class="stat-card">
            <div class="stat-header">
              <span class="stat-label">Networks</span>
              <span class="stat-icon stat-icon-info"><span class="mdi mdi-lan"></span></span>
            </div>
            <div class="stat-value">{{ stats.networks }}</div>
          </div>
        </div>

        <div class="card mb-4 usage-card">
          <div class="card-header">
            <h2>Resource usage</h2>
            <span v-if="usage" class="badge" :class="usage.source === 'host' ? 'badge-success' : 'badge-info'" :title="usage.source === 'host' ? 'Read from the host procfs' : 'Aggregated from running container stats'">
              {{ usage.source === 'host' ? 'host' : 'containers' }}
            </span>
          </div>
          <div class="card-body">
            <div class="usage-metrics">
              <div class="usage-metric">
                <div class="usage-metric-head">
                  <span class="usage-metric-label"><span class="mdi mdi-cpu-64-bit"></span> CPU</span>
                  <span class="usage-metric-value">{{ usage ? usage.cpuPercent.toFixed(1) + '%' : '—' }}</span>
                </div>
                <div class="usage-bar"><div class="usage-fill" :style="{ width: (usage?.cpuPercent ?? 0) + '%' }"></div></div>
                <div class="stat-sub">{{ usage ? usage.cpuSub : 'No data yet' }}</div>
              </div>
              <div class="usage-metric">
                <div class="usage-metric-head">
                  <span class="usage-metric-label"><span class="mdi mdi-memory"></span> Memory</span>
                  <span class="usage-metric-value">{{ usage ? fmtSize(usage.memUsed) + ' / ' + fmtSize(usage.memTotal) : '—' }}</span>
                </div>
                <div class="usage-bar"><div class="usage-fill" :style="{ width: (usage?.memPercent ?? 0) + '%' }"></div></div>
                <div class="stat-sub">{{ usage ? usage.memSub : 'No data yet' }}</div>
              </div>
              <div class="usage-metric">
                <div class="usage-metric-head">
                  <span class="usage-metric-label"><span class="mdi mdi-harddisk"></span> Storage</span>
                  <span class="usage-metric-value">{{ storage ? fmtSize(storage.used) + ' / ' + fmtSize(storage.total) : '—' }}</span>
                </div>
                <div class="usage-bar"><div class="usage-fill" :class="{ 'usage-fill-warn': storage && storage.percent >= 85 }" :style="{ width: (storage?.percent ?? 0) + '%' }"></div></div>
                <div class="stat-sub">{{ storage ? fmtSize(storage.free) + ` free on the ${engineName} data root disk` : 'Not measured yet' }}</div>
              </div>
            </div>
          </div>
        </div>
      </template>

      <NodeIsolationCard :node-id="node.id" class="mb-4" />

      <div v-if="nodeStorageClasses.length" class="card mb-4">
        <div class="card-header">
          <h2>Storage classes <span class="text-muted" style="font-weight: 400">{{ nodeStorageClasses.length }}</span></h2>
          <router-link to="/admin/storage-classes" class="btn btn-sm btn-secondary">Manage</router-link>
        </div>
        <div class="table-wrapper">
          <table>
            <thead><tr><th>Class</th><th>Path</th><th>Capacity</th><th>Reclaim</th></tr></thead>
            <tbody>
              <tr v-for="c in nodeStorageClasses" :key="c.id">
                <td>
                  <span class="cell-text">
                    <span class="cell-title">
                      {{ c.display_name || c.name }}
                      <span v-if="c.is_default" class="badge badge-info">default</span>
                      <span v-if="!c.enabled" class="badge">disabled</span>
                      <span v-if="c.shared" class="badge" :title="c.server_id === node.id ? 'Same filesystem on every node of the cluster' : 'Registered on ' + (c.server_name || 'another node') + '; same filesystem on every node of the cluster'">shared</span>
                    </span>
                    <span class="cell-sub mono">{{ c.name }}</span>
                  </span>
                </td>
                <td><span class="mono">{{ c.path }}</span></td>
                <td class="class-capacity">
                  <template v-if="classUsedPercent(c) !== null">
                    <div class="usage-metric-head">
                      <span class="cell-sub">{{ fmtSize(c.capacity_bytes! - Math.min(c.capacity_bytes!, c.available_bytes ?? 0)) }} / {{ fmtSize(c.capacity_bytes) }}</span>
                      <span class="cell-sub">{{ classUsedPercent(c)!.toFixed(0) }}%</span>
                    </div>
                    <div class="usage-bar"><div class="usage-fill" :class="{ 'usage-fill-warn': classUsedPercent(c)! >= 85 }" :style="{ width: classUsedPercent(c) + '%' }"></div></div>
                  </template>
                  <span v-else class="text-muted">Not measured yet</span>
                </td>
                <td>{{ c.reclaim_policy }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- Devices arrive disabled until opted in. -->
      <template v-if="gpuInfo && gpuInfo.enabled">
        <h2 class="section-title">GPUs</h2>
        <div class="card mb-4">
          <div class="card-header">
            <h2>Devices <span class="text-muted" style="font-weight: 400">{{ gpuInfo.devices.length }}</span></h2>
            <button class="btn btn-sm btn-secondary" :disabled="gpuRescanning" @click="rescanGpus">
              <span class="mdi" :class="gpuRescanning ? 'mdi-loading mdi-spin' : 'mdi-refresh'"></span>
              {{ gpuRescanning ? 'Rescanning…' : 'Rescan GPUs' }}
            </button>
          </div>
          <div v-if="!gpuInfo.toolkit_present" class="card-body">
            <p class="text-muted">
              No GPU has been found on this node, and {{ engineName }} has no <code>nvidia</code> runtime registered.
              If the NVIDIA Container Toolkit is installed, <strong>Rescan GPUs</strong> probes the node anyway
              and reports why it fails if it does.
            </p>
          </div>
          <div v-else-if="!gpuInfo.devices.length" class="card-body">
            <p class="text-muted">No GPUs discovered on this node yet.</p>
          </div>
          <div v-else class="table-wrapper">
            <table>
              <thead><tr><th>Model</th><th>UUID</th><th>Memory</th><th>Utilization</th><th>Used by</th><th>Enabled</th><th>Mode</th></tr></thead>
              <tbody>
                <tr v-for="dev in gpuInfo.devices" :key="dev.id">
                  <td>
                    {{ dev.model || dev.vendor }} <span class="text-muted">#{{ dev.index }}</span>
                    <span v-if="dev.missing" class="badge badge-warning" style="margin-left: 4px" :title="dev.last_seen_at ? 'Last seen ' + new Date(dev.last_seen_at).toLocaleString() : ''">missing</span>
                  </td>
                  <td><code>{{ dev.uuid }}</code></td>
                  <td>{{ gpuMemory(dev) }}</td>
                  <td :title="dev.sampled_at ? 'Sampled ' + new Date(dev.sampled_at).toLocaleString() : ''">{{ dev.utilization_pct != null ? dev.utilization_pct + '%' : '—' }}</td>
                  <td>
                    <span v-if="gpuInfo.holders_unknown" class="text-muted" title="The node could not be asked which containers hold its cards">unknown</span>
                    <span v-else-if="!dev.holders.length" class="text-muted">—</span>
                    <div v-for="h in dev.holders" :key="`${h.app_id}-${h.job}`">
                      <RouterLink :to="{ name: 'admin-workspace-detail', params: { id: h.workspace_id } }" :title="`Workspace #${h.workspace_id}`">{{ h.app_name || `app #${h.app_id}` }}</RouterLink>
                      <span v-if="h.job" class="badge badge-info" style="margin-left: 4px">job</span>
                    </div>
                  </td>
                  <td>
                    <label class="switch">
                      <input type="checkbox" :checked="dev.enabled" :disabled="gpuBusy === dev.id" @change="setGpu(dev, { enabled: !dev.enabled })" />
                      <span>{{ dev.enabled ? 'Enabled' : 'Disabled' }}</span>
                    </label>
                  </td>
                  <td>
                    <select class="form-select form-select-sm" :value="String(dev.shared)" :disabled="gpuBusy === dev.id || !dev.enabled" @change="setGpu(dev, { shared: ($event.target as HTMLSelectElement).value === 'true' })">
                      <option value="true">Shared</option>
                      <option value="false">Dedicated</option>
                    </select>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </template>

      <!-- Details -->
      <h2 class="section-title">Details</h2>
      <div class="card mb-4">
        <div class="card-body details">
          <div class="detail">
            <span class="text-muted">Connectivity</span>
            <span>{{ connectivityLabel() }}</span>
          </div>
          <div class="detail">
            <span class="text-muted">Access mode</span>
            <span>{{ accessModeLabel }}<span v-if="node.access_mode === 'api' && node.tls_enabled" class="mdi mdi-lock-outline" title="TLS" style="margin-left: 4px"></span></span>
          </div>
          <div class="detail">
            <span class="text-muted">Address</span>
            <span><code v-if="node.address">{{ node.address }}</code><span v-else>{{ node.is_local ? 'local socket' : '—' }}</span></span>
          </div>
          <div v-if="!node.is_local" class="detail">
            <span class="text-muted">Agent version</span>
            <span>
              {{ node.agent_version || '—' }}
              <span v-if="agentBadge" class="badge" :class="agentBadge.cls" :title="agentBadge.title">{{ agentBadge.label }}</span>
              <button
                v-if="agentBadge"
                type="button"
                class="agent-upgrade-link"
                @click="showJoinCommand(true)"
              >Upgrade</button>
            </span>
          </div>
          <div v-if="node.engine_version && !onPodman" class="detail">
            <span class="text-muted">Docker engine</span>
            <span>
              {{ node.engine_version }}
              <span
                v-if="engineBelow(node.engine_version, MIN_ENGINE_VERSION)"
                class="badge badge-warning"
                :title="`Miabi requires Docker Engine ≥ ${MIN_ENGINE_VERSION}. Upgrade Docker on this node before the next release, or it will stop accepting deployments.`"
              >Upgrade — below {{ MIN_ENGINE_VERSION }}</span>
            </span>
          </div>
          <div class="detail">
            <span class="text-muted">Handle</span>
            <span><code>{{ node.name || '—' }}</code></span>
          </div>
          <div class="detail">
            <span class="text-muted">Last seen</span>
            <span>{{ node.is_local ? 'now (manager)' : fmtDateTime(node.last_seen_at) }}</span>
          </div>
          <div class="detail">
            <span class="text-muted">Added</span>
            <span>{{ fmtDateTime(node.created_at) }}</span>
          </div>
        </div>
      </div>

      <!-- Manager only; includes swarm members that are not Miabi nodes. -->
      <div v-if="node.is_local && clusterMembers.length" class="card mb-4">
        <div class="card-header">
          <h2>Cluster nodes <span class="text-muted" style="font-weight: 400">{{ clusterMembers.length }}</span></h2>
        </div>
        <div class="table-wrapper">
          <table>
            <thead>
              <tr>
                <th>Hostname</th><th>Role</th><th>Capacity</th><th>Tasks</th>
                <th>Availability</th><th>State</th><th>Engine</th><th>Miabi node</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="m in clusterMembers" :key="m.id">
                <td>
                  <span class="cell-title">{{ m.hostname || '—' }}</span>
                  <div v-if="m.addr || m.os" class="cell-sub">
                    <code v-if="m.addr">{{ m.addr }}</code>
                    <span v-if="m.addr && m.os"> · </span>
                    <span v-if="m.os">{{ m.os }}/{{ m.arch }}</span>
                  </div>
                </td>
                <td>
                  <span class="badge" :class="memberRoleClass(m)">{{ memberRole(m) }}</span>
                  <span v-if="m.leader" class="badge badge-info" style="margin-left: 4px" title="Raft leader">leader</span>
                </td>
                <!-- Reported over the swarm control plane, so known even for an unmanaged member without host metrics. -->
                <td class="cell-sub">
                  <template v-if="m.nano_cpus || m.memory_bytes">
                    <span v-if="m.nano_cpus"><span class="mdi mdi-cpu-64-bit"></span> {{ fmtCores(m.nano_cpus) }}</span>
                    <span v-if="m.nano_cpus && m.memory_bytes"> · </span>
                    <span v-if="m.memory_bytes"><span class="mdi mdi-memory"></span> {{ fmtSize(m.memory_bytes) }}</span>
                  </template>
                  <template v-else>—</template>
                </td>
                <td class="cell-sub" :title="`${m.tasks} running service task(s) scheduled here`">{{ m.tasks }}</td>
                <td>
                  <select
                    class="avail-select form-select"
                    :value="m.availability || 'active'"
                    :disabled="availBusy === m.id"
                    :title="'active — schedulable · pause — no new tasks · drain — reschedule its tasks away (do this before a reboot; they do not come back on their own)'"
                    @change="onAvailabilityChange(m, $event)"
                  >
                    <option value="active">active</option>
                    <option value="pause">pause</option>
                    <option value="drain">drain</option>
                  </select>
                </td>
                <td><span class="badge" :class="memberStateClass(m)">{{ m.state || 'unknown' }}</span></td>
                <td class="cell-sub">{{ m.engine_version || '—' }}</td>
                <td>
                  <a v-if="m.managed" style="cursor: pointer" @click.prevent="router.push(`/admin/nodes/${m.server_id}`)" href="#">{{ m.server_name }}<span v-if="m.is_manager" class="cell-sub"> (this node)</span></a>
                  <span
                    v-else
                    class="badge badge-warning"
                    title="A swarm member with no Miabi agent. It runs tasks fine — Swarm schedules them itself — but Miabi has no Docker connection to it, so apps placed here have no metrics, no stats and no shell. Logs and uptime still work (the manager reports them). Add it as a Miabi node to get the rest."
                  >unmanaged</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <!-- An unmanaged member's app runs but shows no metrics, which is not obvious, so state it once. -->
        <div v-if="unmanagedMembers > 0" class="card-body text-muted text-sm" style="padding-top: 0">
          <span class="mdi mdi-information-outline"></span>
          {{ unmanagedMembers }} swarm member(s) have no Miabi agent. They run tasks normally, and
          logs and uptime still work — but an app scheduled there shows no metrics, stats or shell,
          because Miabi has no Docker connection to the node.
        </div>
      </div>

      <!-- Sourced from the manager, so it works when the node is offline or agentless and the containers list is empty. -->
      <div v-if="swarmNodeID" class="card mb-4">
        <div class="card-header">
          <h2>Cluster tasks <span class="text-muted" style="font-weight: 400">{{ nodeTasks.length }}</span></h2>
          <span class="text-muted text-sm">Service replicas the Swarm scheduler placed on this node.</span>
        </div>
        <div v-if="tasksLoading" class="card-body text-muted text-sm">Loading…</div>
        <div v-else-if="nodeTasks.length === 0" class="card-body text-muted text-sm">
          No service tasks are scheduled here.
        </div>
        <div v-else class="table-wrapper">
          <table>
            <thead><tr><th>Service</th><th>Image</th><th>State</th><th>Desired</th><th>Updated</th></tr></thead>
            <tbody>
              <tr v-for="t in nodeTasks" :key="t.id">
                <td class="cell-title">
                  {{ t.service_name || '—' }}<span v-if="t.slot" class="cell-sub"> · replica {{ t.slot }}</span>
                  <div v-if="t.error" class="cell-sub text-bad">{{ t.error }}</div>
                  <div v-else-if="t.message" class="cell-sub">{{ t.message }}</div>
                </td>
                <td class="cell-sub mono">{{ t.image || '—' }}</td>
                <td><span class="badge" :class="taskStateClass(t)">{{ t.state }}</span></td>
                <td class="cell-sub">{{ t.desired_state }}</td>
                <td class="cell-sub">{{ t.updated_at ? new Date(t.updated_at).toLocaleString() : '—' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div v-if="offline" class="card mb-4">
        <div class="empty-state">
          <span class="mdi mdi-lan-disconnect" style="font-size: 40px; color: var(--text-muted)"></span>
          <h3>Node offline</h3>
          <p>Docker resources are unavailable until the agent reconnects.</p>
        </div>
      </div>

      <template v-else>
        <!-- Miabi runtime (the manager/agent container on this node) -->
        <div v-if="stats?.self_container" class="card mb-4">
          <div class="card-header">
            <h2>Miabi Runtime</h2>
            <span class="badge badge-info badge-dot" title="Protected from stop, restart and removal">protected</span>
          </div>
          <div class="card-body">
            <p class="text-muted" style="margin-bottom: 8px">
              This node runs the Miabi {{ node.is_local ? 'control plane (manager)' : 'agent' }}. It can't be stopped, restarted or removed from the containers list.
            </p>
            <div class="gw-meta">
              <span class="gw-meta-item" title="Container"><span class="mdi mdi-cube-outline"></span> <code>{{ stats.self_container.name }}</code></span>
            </div>
            <div class="gw-stats">
              <div class="gw-stat">
                <span class="gw-stat-label"><span class="mdi mdi-cpu-64-bit"></span> CPU</span>
                <span class="gw-stat-value">{{ selfStat ? selfStat.cpu_percent.toFixed(1) + '%' : '—' }}</span>
              </div>
              <div class="gw-stat">
                <span class="gw-stat-label"><span class="mdi mdi-memory"></span> Memory</span>
                <span class="gw-stat-value">{{ selfStat ? fmtSize(selfStat.memory_usage_bytes) : '—' }}</span>
                <span v-if="selfStat" class="gw-stat-sub">{{ selfStat.memory_percent.toFixed(0) }}% of {{ fmtSize(selfStat.memory_limit_bytes) }}</span>
              </div>
              <div class="gw-stat">
                <span class="gw-stat-label"><span class="mdi mdi-download"></span> Net In</span>
                <span class="gw-stat-value">{{ selfStat ? fmtSize(selfStat.network_rx_bytes) : '—' }}</span>
              </div>
              <div class="gw-stat">
                <span class="gw-stat-label"><span class="mdi mdi-upload"></span> Net Out</span>
                <span class="gw-stat-value">{{ selfStat ? fmtSize(selfStat.network_tx_bytes) : '—' }}</span>
              </div>
            </div>
          </div>
        </div>

        <!-- Edge gateway -->
        <div v-if="isEdge" class="card mb-4">
          <div class="card-header">
            <h2>Edge Gateway</h2>
            <span class="badge badge-dot" :class="gwBadge.cls">{{ gwBadge.text }}</span>
          </div>
          <div class="card-body">
            <p class="text-muted" style="margin-bottom: 8px">
              <template v-if="gateway?.provider_cluster">
                This node terminates TLS and serves the routes of the <strong>{{ gateway.provider_cluster }}</strong> location via a Goma Gateway.
              </template>
              <template v-else>This node terminates TLS and serves its own routes via a Goma Gateway.</template>
            </p>
            <div v-if="gateway?.legacy_provider_cluster" class="gw-drift">
              <span class="mdi mdi-alert-outline"></span>
              <span>
                The customised gateway config still polls this node's endpoint. It keeps working, but the
                <strong>{{ gateway.legacy_provider_cluster }}</strong> location now publishes its config at
                <code>/api/v1/providers/{{ gateway.legacy_provider_cluster }}</code>. Reset the config to default, or point
                <code>providers.http.endpoint</code> there, then redeploy the gateway.
              </span>
            </div>
            <div v-if="gateway?.image || node.gateway_deployed_at || gateway?.imported || gateway?.redis_enabled || gateway" class="gw-meta">
              <span v-if="gateway?.imported" class="badge badge-info" title="Adopted from an existing container">imported</span>
              <span v-if="gateway?.config_encrypted" class="badge badge-success" :title="configEncryptionTitle">
                <span class="mdi mdi-lock-outline"></span> encrypted{{ gateway.config_key_scope === 'shared' ? ' · shared key' : gateway.config_key_scope === 'cluster' ? ' · location key' : '' }}
              </span>
              <span v-else-if="gateway" class="badge badge-warning" :title="configEncryptionTitle">
                <span class="mdi mdi-lock-open-variant-outline"></span> not encrypted
              </span>
              <span v-if="gateway?.redis_enabled" class="badge badge-neutral" :title="gateway?.redis_shared ? 'Shared cache + rate limiting via the platform Redis' : 'Shared cache + rate limiting via a per-node Redis on this node'"><span class="mdi mdi-database"></span> redis{{ gateway?.redis_shared ? ' · shared' : '' }}</span>
              <span v-if="gateway?.image" class="gw-meta-item" title="Gateway image"><span class="mdi mdi-package-variant-closed"></span> <code>{{ gateway.image }}</code></span>
              <span v-if="gateway?.imported && gateway?.container" class="gw-meta-item" title="Tracked container"><span class="mdi mdi-cube-outline"></span> <code>{{ gateway.container }}</code></span>
              <span v-if="node.gateway_deployed_at" class="gw-meta-item" title="Last deployed"><span class="mdi mdi-clock-outline"></span> {{ new Date(node.gateway_deployed_at).toLocaleString() }}</span>
            </div>

            <!-- Safe update progression (test container → observe → promote) -->
            <div v-if="gwUpdate && (gwUpdating || gwUpdate.phase === 'failed')" class="gw-update">
              <p class="text-sm" style="margin: 0 0 10px">
                Updating gateway <code v-if="gwUpdate.to_image">{{ gwUpdate.to_image }}</code>
                <span class="badge badge-info" style="margin-left: 6px">test → promote</span>
              </p>
              <ol v-if="gwUpdate.phase !== 'failed'" class="upgrade-steps">
                <li v-for="step in GW_UPDATE_STEPS" :key="step" class="upgrade-step" :class="`is-${gwPhaseState(step)}`">
                  <span class="upgrade-step-mark" aria-hidden="true">
                    <span v-if="gwPhaseState(step) === 'done'" class="mdi mdi-check-circle"></span>
                    <span v-else-if="gwPhaseState(step) === 'current'" class="mdi mdi-loading mdi-spin"></span>
                    <span v-else class="mdi mdi-circle-outline"></span>
                  </span>
                  <span class="upgrade-step-label">{{ gwPhaseLabel(step) }}</span>
                </li>
              </ol>
              <div v-else class="gw-update-fail">
                <span class="mdi mdi-alert-circle-outline"></span>
                <div>
                  <p style="margin: 0"><strong>Update failed.</strong> {{ gwUpdate.error }}</p>
                  <p class="text-muted" style="margin: 2px 0 0; font-size: 12px">The previous gateway is still running — it was never replaced. Adjust the image and try again.</p>
                </div>
              </div>
              <p v-if="gwUpdate.phase !== 'failed'" class="text-muted" style="font-size: 12px; margin: 8px 0 0">
                <span class="mdi mdi-shield-check-outline"></span>
                The new image runs as a test container first; the live gateway is only replaced once it stays healthy.
              </p>
            </div>

            <div v-if="gateway?.running" class="gw-stats">
              <div class="gw-stat">
                <span class="gw-stat-label"><span class="mdi mdi-cpu-64-bit"></span> CPU</span>
                <span class="gw-stat-value">{{ gwStats ? gwStats.cpu_percent.toFixed(1) + '%' : '—' }}</span>
              </div>
              <div class="gw-stat">
                <span class="gw-stat-label"><span class="mdi mdi-memory"></span> Memory</span>
                <span class="gw-stat-value">{{ gwStats ? fmtSize(gwStats.memory_usage_bytes) : '—' }}</span>
                <span v-if="gwStats" class="gw-stat-sub">{{ gwStats.memory_percent.toFixed(0) }}% of {{ fmtSize(gwStats.memory_limit_bytes) }}</span>
              </div>
              <div class="gw-stat">
                <span class="gw-stat-label"><span class="mdi mdi-download"></span> Net In</span>
                <span class="gw-stat-value">{{ gwStats ? fmtSize(gwStats.network_rx_bytes) : '—' }}</span>
              </div>
              <div class="gw-stat">
                <span class="gw-stat-label"><span class="mdi mdi-upload"></span> Net Out</span>
                <span class="gw-stat-value">{{ gwStats ? fmtSize(gwStats.network_tx_bytes) : '—' }}</span>
              </div>
            </div>

            <label class="form-label" style="margin-bottom: 4px">Image</label>
            <div class="gw-image">
              <input v-model="gwImage" class="form-input" :placeholder="gateway?.image_effective || 'jkaninda/goma-gateway:latest'" />
              <button class="btn btn-secondary btn-sm" :disabled="gwImgSaving" @click="saveImage">Set image</button>
            </div>
            <p class="text-muted" style="font-size: 12px; margin: 4px 0 14px">Override the gateway image/tag for this node (blank = default <code>{{ gateway?.image_effective }}</code>). Redeploy to apply.</p>

            <div class="flex items-center gap-2">
              <button class="btn btn-primary btn-sm" :disabled="gwBusy || gwUpdating" @click="deployGateway">
                <span class="mdi mdi-rocket-launch-outline"></span> {{ gateway?.deployed && !gateway?.imported ? 'Reinstall' : 'Install' }}
              </button>
              <button v-if="gateway?.deployed && !gateway?.imported" class="btn btn-secondary btn-sm" :disabled="gwBusy || gwUpdating" title="Validate the new image as a test container, then promote it with no downtime" @click="updateGateway">
                <span class="mdi mdi-update"></span> {{ gwUpdating ? 'Updating…' : 'Update' }}
              </button>
              <button class="btn btn-secondary btn-sm" :disabled="gwBusy" @click="openImportGateway"><span class="mdi mdi-import"></span> Import existing</button>
              <button class="btn btn-secondary btn-sm" @click="openConfig"><span class="mdi mdi-file-cog-outline"></span> Edit config</button>
              <button v-if="gateway?.deployed" class="btn btn-danger btn-sm" :disabled="gwBusy" @click="showTeardown = true">{{ gateway?.imported ? 'Stop managing' : 'Teardown' }}</button>
            </div>
            <p v-if="gateway?.imported" class="text-muted" style="font-size: 12px; margin-top: 8px">
              This gateway was imported — Miabi tracks the existing container without recreating it. Reinstall to replace it with a managed gateway.
            </p>
          </div>
        </div>

        <!-- All Containers -->
        <div class="card mb-4">
          <div class="card-header">
            <h2>All Containers <span class="text-muted" style="font-weight: 400">{{ containers.length }}</span></h2>
            <div class="flex items-center gap-2">
              <button class="btn btn-secondary btn-sm" @click="router.push(`/admin/nodes/${id}/import`)"><span class="mdi mdi-import"></span> Import existing</button>
              <label class="flex items-center gap-1 text-sm"><input v-model="showAllContainers" type="checkbox" @change="loadResources" /> include stopped</label>
            </div>
          </div>
          <div v-if="containers.length === 0" class="empty-state" style="padding: 24px"><p class="text-muted">No containers.</p></div>
          <div v-else class="table-wrapper">
            <table class="ctable">
              <thead>
                <tr><th>Name</th><th>CPU</th><th>Memory</th><th>Net</th><th>Health</th><th>Ports</th><th>Image</th><th>Status</th><th>Actions</th><th>Updated</th></tr>
              </thead>
              <tbody>
                <tr v-for="c in containers" :key="c.id" class="row-clickable" @click="router.push(`/admin/nodes/${id}/containers/${c.id}`)">
                  <td>
                    <div class="name-cell">
                      <span class="trunc" :title="cname(c)">{{ cname(c) }}</span>
                      <span v-if="isPlatform(c.labels)" class="badge badge-warning" :title="lockReason(c.labels)">platform</span>
                      <span v-else-if="isManaged(c.labels)" class="badge badge-info" title="Managed by Miabi">managed</span>
                    </div>
                  </td>
                  <td class="cell-sub">{{ cstats[c.id] ? cstats[c.id].cpu_percent.toFixed(2) + '%' : '—' }}</td>
                  <td class="cell-sub">{{ cstats[c.id] ? fmtSize(cstats[c.id].memory_usage_bytes) : '—' }}</td>
                  <td class="cell-sub">{{ rate(c) }}</td>
                  <td><span class="badge" :class="healthClass(c.health)">{{ c.health || 'none' }}</span></td>
                  <td class="cell-sub">{{ fmtPorts(c) }}</td>
                  <td class="trunc cell-sub" :title="c.image">{{ c.image }}</td>
                  <td class="cell-sub">{{ c.status }}</td>
                  <!-- The server refuses all three with a 409 on protected containers; stopping the platform's Postgres once took the panel down. -->
                  <td class="text-right table-actions" @click.stop>
                    <button class="btn-icon btn-icon-muted" :title="isProtected(c.labels) ? lockReason(c.labels) : 'Restart'" :aria-label="isProtected(c.labels) ? lockReason(c.labels) : 'Restart'" :disabled="cbusy === c.id || isProtected(c.labels)" @click="containerAction(c, 'restartContainer', 'Restarted')"><span class="mdi mdi-restart"></span></button>
                    <button v-if="c.state === 'running'" class="btn-icon btn-icon-muted" :title="isProtected(c.labels) ? lockReason(c.labels) : 'Stop'" :aria-label="isProtected(c.labels) ? lockReason(c.labels) : 'Stop'" :disabled="cbusy === c.id || isProtected(c.labels)" @click="containerAction(c, 'stopContainer', 'Stopped')"><span class="mdi mdi-stop"></span></button>
                    <button class="btn-icon btn-icon-danger" :title="lockReason(c.labels) || 'Remove'" :aria-label="lockReason(c.labels) || 'Remove'" :disabled="cbusy === c.id || isManaged(c.labels) || isProtected(c.labels)" @click="toRemoveContainer = c"><span class="mdi mdi-delete-outline"></span></button>
                  </td>
                  <td class="cell-sub">{{ statsUpdatedAt ? new Date(statsUpdatedAt).toLocaleTimeString() : '—' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <!-- Published host ports -->
        <div class="card mb-4">
          <div class="card-header">
            <h2>Published ports <span class="text-muted" style="font-weight: 400">{{ nodePorts.length }}</span></h2>
            <span class="text-muted" style="font-size: 12px">Host ports in use on this node — bind a new one only to a free port.</span>
          </div>
          <div v-if="nodePorts.length === 0" class="empty-state" style="padding: 24px"><p class="text-muted">No host ports published.</p></div>
          <div v-else class="table-wrapper">
            <table>
              <thead><tr><th>Host port</th><th>Protocol</th><th>Container port</th><th>Owner</th></tr></thead>
              <tbody>
                <tr v-for="p in nodePorts" :key="`${p.host_port}/${p.protocol}/${p.container_id}`">
                  <td class="mono">{{ p.host_port }}</td>
                  <td class="cell-sub">{{ p.protocol }}</td>
                  <td class="cell-sub">{{ p.private_port || '—' }}</td>
                  <td class="cell-sub">
                    {{ p.container }}
                    <span class="badge" :class="p.managed ? 'badge-info' : 'badge-neutral'" style="margin-left: 6px">{{ p.managed ? 'Miabi' : 'external' }}</span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <!-- All Volumes -->
        <div class="card mb-4">
          <div class="card-header">
            <h2>All Volumes <span class="text-muted" style="font-weight: 400">{{ volumes.length }}</span></h2>
            <form class="flex items-center gap-2" @submit.prevent="createVolume">
              <input v-model="newVolume" class="form-input form-input-sm" placeholder="volume name" aria-label="Volume name" style="max-width: 180px" />
              <button class="btn btn-primary btn-sm" :disabled="!newVolume.trim()">Create</button>
            </form>
          </div>
          <div v-if="volumes.length === 0" class="empty-state" style="padding: 24px"><p class="text-muted">No volumes.</p></div>
          <div v-else class="table-wrapper">
            <table>
              <thead><tr><th>Name</th><th>Driver</th><th>Mountpoint</th><th></th></tr></thead>
              <tbody>
                <tr v-for="v in volumes" :key="v.name">
                  <td class="trunc mono" :title="v.name">{{ v.name }}<span v-if="isManaged(v.labels)" class="badge badge-info" style="margin-left: 6px">managed</span></td>
                  <td class="cell-sub">{{ v.driver }}</td>
                  <td class="trunc cell-sub mono" :title="v.mountpoint">{{ v.mountpoint || '—' }}</td>
                  <td class="text-right">
                    <button class="btn-icon btn-icon-danger" :title="isManaged(v.labels) ? 'Managed by Miabi' : 'Remove'" :aria-label="isManaged(v.labels) ? 'Managed by Miabi' : 'Remove'" :disabled="isManaged(v.labels)" @click="removeVolume(v)"><span class="mdi mdi-delete-outline"></span></button>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <!-- All Networks -->
        <div class="card mb-4">
          <div class="card-header">
            <h2>All Networks <span class="text-muted" style="font-weight: 400">{{ networks.length }}</span></h2>
            <form class="flex items-center gap-2" @submit.prevent="createNetwork">
              <input v-model="newNetwork" class="form-input form-input-sm" placeholder="network name" aria-label="Network name" style="max-width: 180px" />
              <button class="btn btn-primary btn-sm" :disabled="!newNetwork.trim()">Create</button>
            </form>
          </div>
          <div v-if="networks.length === 0" class="empty-state" style="padding: 24px"><p class="text-muted">No networks.</p></div>
          <div v-else class="table-wrapper">
            <table>
              <thead><tr><th>Name</th><th>Driver</th><th>Scope</th><th></th></tr></thead>
              <tbody>
                <tr v-for="n in networks" :key="n.id">
                  <td class="trunc mono" :title="n.name">{{ n.name }}<span v-if="isManaged(n.labels)" class="badge badge-info" style="margin-left: 6px">managed</span></td>
                  <td class="cell-sub">{{ n.driver }}</td>
                  <td class="cell-sub">{{ n.scope }}</td>
                  <td class="text-right">
                    <button class="btn-icon btn-icon-danger" :title="isManaged(n.labels) ? 'Managed by Miabi' : 'Remove'" :aria-label="isManaged(n.labels) ? 'Managed by Miabi' : 'Remove'" :disabled="isManaged(n.labels)" @click="removeNetwork(n)"><span class="mdi mdi-delete-outline"></span></button>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

      </template>
    </template>

    <Teleport to="body">
      <AppModal v-if="showConfig" max-width="760px" @close="showConfig = false">
        <div class="modal-header">
          <h3>Gateway config — {{ node?.name }}</h3>
          <button class="btn-icon btn-icon-muted" aria-label="Close" @click="showConfig = false"><span class="mdi mdi-close"></span></button>
        </div>
        <div class="modal-body">
          <p class="text-muted" style="margin-bottom: 10px; font-size: 13px">
            The node's <code>goma.yml</code>. The provider token is injected as <code>${INSTANCE_API_KEY}</code> at deploy — don't hardcode it. Listens on 80/443. <strong>Redeploy</strong> the gateway to apply.
          </p>
          <textarea v-model="cfgText" class="form-input editor" spellcheck="false" rows="20"></textarea>
        </div>
        <div class="modal-footer">
          <button type="button" class="btn btn-ghost" @click="cfgText = cfgDefault">Reset to default</button>
          <div class="flex items-center gap-2" style="margin-left: auto">
            <button type="button" class="btn btn-secondary" @click="showConfig = false">Cancel</button>
            <button type="button" class="btn btn-primary" :disabled="cfgSaving" @click="saveConfig">{{ cfgSaving ? 'Saving…' : 'Save' }}</button>
          </div>
        </div>
      </AppModal>
    </Teleport>

    <Teleport to="body">
      <AppModal v-if="showEdit" @close="showEdit = false">
        <div class="modal-header">
          <h3>Edit node</h3>
          <button class="btn-icon btn-icon-muted" aria-label="Close" @click="showEdit = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="submitEdit">
          <div class="modal-body">
            <div class="form-group">
              <label class="form-label">Display name</label>
              <!-- The handle is fixed at creation because an edge gateway polls a URL built from it. -->
              <input v-model="editForm.display_name" class="form-input" placeholder="e.g. Frankfurt Edge" required autofocus />
            </div>
            <p class="conn-note" style="margin-bottom: 0">
              <span class="mdi mdi-lan-connect"></span>
              Connectivity, access mode and Docker endpoint moved to their own action —
              use <strong>Change connectivity</strong> to edit how Miabi reaches and exposes this node.
            </p>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showEdit = false">Cancel</button>
            <button type="submit" class="btn btn-primary" :disabled="editSaving">{{ editSaving ? 'Saving…' : 'Save changes' }}</button>
          </div>
        </form>
      </AppModal>
    </Teleport>

    <Teleport to="body">
      <AppModal v-if="showPool" @close="showPool = false">
        <div class="modal-header">
          <h3>Node pool — {{ node?.name }}</h3>
          <button class="btn-icon btn-icon-muted" aria-label="Close" @click="showPool = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="savePool">
          <div class="modal-body">
            <div class="form-group" style="margin-bottom: 0">
              <label class="form-label">Pool</label>
              <input v-model="poolForm" class="form-input mono" placeholder="e.g. pro" autofocus />
              <p class="form-hint">
                Workspaces whose plan names this pool run on its nodes, and plans without a pool never land here
                (Enterprise plan placement). Empty takes the node out of its pool. Running workloads stay where they are.
              </p>
            </div>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showPool = false">Cancel</button>
            <button type="submit" class="btn btn-primary" :disabled="poolSaving">{{ poolSaving ? 'Saving…' : 'Save' }}</button>
          </div>
        </form>
      </AppModal>
    </Teleport>

    <!-- Change connectivity — impactful reachability settings, gated by a warning. -->
    <Teleport to="body">
      <AppModal v-if="showConnectivity" @close="showConnectivity = false">
        <div class="modal-header">
          <h3>Change connectivity — {{ node?.name }}</h3>
          <button class="btn-icon btn-icon-muted" aria-label="Close" @click="showConnectivity = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="submitConnectivity">
          <div class="modal-body">
            <div class="conn-warning">
              <span class="mdi mdi-alert-outline"></span>
              <div>
                <strong>This can interrupt running workloads.</strong>
                Changing how Miabi reaches and exposes this node may briefly disconnect the
                apps and databases already running on it — containers can become temporarily
                unreachable, and external routes and SSL for those services may need to re-sync.
                Apply during a maintenance window.
                <div v-if="connImpact && (connImpact.apps || connImpact.databases)" class="conn-impact">
                  <span class="mdi mdi-cube-outline"></span>
                  This node runs
                  <strong>{{ connImpact.apps }} app{{ connImpact.apps === 1 ? '' : 's' }}</strong>
                  and
                  <strong>{{ connImpact.databases }} database{{ connImpact.databases === 1 ? '' : 's' }}</strong>
                  that may be affected.
                </div>
              </div>
            </div>
            <div class="form-group">
              <span class="form-label label-row">
                Connectivity
                <FieldInfo :items="CONNECTIVITY_TYPES" title="Connectivity types explained" />
              </span>
              <select v-model="connForm.connectivity" class="form-select">
                <option v-for="o in connectivityOptions" :key="o.value" :value="o.value">{{ o.label }}</option>
              </select>
              <p class="form-hint">{{ connConnectivityDesc }}</p>
              <p v-if="becomesAdditionalGateway" class="form-hint">
                This swarm member becomes an <strong>additional gateway</strong> for its location: it serves the location's routes
                alongside the gateway node, but orders no certificates, so only routes with a custom or DNS-01 certificate get valid TLS
                here. DNS keeps pointing at the location's public address; send traffic to this node with a load balancer or your own records.
              </p>
              <p v-if="node?.is_local" class="text-muted" style="font-size: 12px; margin-top: 4px">
                As the manager, this node can run its own Goma gateway — install a fresh one or import an existing one.
              </p>
            </div>
            <template v-if="!node?.is_local">
              <div class="form-group">
                <span class="form-label label-row">
                  Access mode
                  <FieldInfo :items="ACCESS_MODES" title="Access modes explained" />
                </span>
                <select v-model="connForm.access_mode" class="form-select">
                  <option v-for="o in ACCESS_MODES" :key="o.value" :value="o.value">{{ o.label }}</option>
                </select>
                <p class="form-hint">{{ connAccessModeDesc }}</p>
              </div>
              <template v-if="connForm.access_mode === 'api'">
                <div class="form-group">
                  <label class="form-label">Docker endpoint</label>
                  <input v-model="connForm.docker_endpoint" class="form-input" :placeholder="connEndpointPlaceholder" required style="font-family: monospace" />
                </div>
                <div class="form-group">
                  <label class="form-label">TLS <span class="text-muted">(leave blank to keep existing)</span></label>
                  <textarea v-model="connForm.tls_ca_cert" class="form-input" rows="2" placeholder="CA certificate (PEM)" style="font-family: monospace; font-size: 12px"></textarea>
                  <textarea v-model="connForm.tls_cert" class="form-input" rows="2" placeholder="Client certificate (PEM) — for mTLS" style="font-family: monospace; font-size: 12px; margin-top: 6px"></textarea>
                  <textarea v-model="connForm.tls_key" class="form-input" rows="2" placeholder="Client key (PEM) — stored encrypted" style="font-family: monospace; font-size: 12px; margin-top: 6px"></textarea>
                </div>
              </template>
              <div v-if="connForm.access_mode !== 'api'" class="form-group">
                <label class="form-label">Address <span class="text-muted">(host/IP the proxy reaches published ports at)</span></label>
                <input v-model="connForm.address" class="form-input" placeholder="e.g. 10.0.0.7" />
              </div>
            </template>
            <label class="conn-ack">
              <input type="checkbox" v-model="connAck" />
              <span>I understand this may temporarily interrupt apps and databases running on this node.</span>
            </label>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showConnectivity = false">Cancel</button>
            <button type="submit" class="btn btn-primary" :disabled="connSaving || !connAck">{{ connSaving ? 'Applying…' : 'Apply change' }}</button>
          </div>
        </form>
      </AppModal>
    </Teleport>

    <Teleport to="body">
      <AppModal v-if="showImportGw" @close="showImportGw = false">
        <div class="modal-header">
          <h3>Import existing gateway</h3>
          <button class="btn-icon btn-icon-muted" aria-label="Close" @click="showImportGw = false"><span class="mdi mdi-close"></span></button>
        </div>
        <div class="modal-body">
          <p class="text-muted" style="font-size: 13px; margin-bottom: 12px">
            Adopt a Goma gateway that already runs on this node, instead of installing a new one. The container keeps running — Miabi just tracks it (zero downtime) and copies its current <code>goma.yml</code> as the node's gateway config.
          </p>
          <div v-if="gwCandidatesLoading" class="empty-state"><p class="text-muted">Scanning for gateway containers…</p></div>
          <div v-else-if="gwCandidates.length === 0" class="empty-state">
            <p class="text-muted">No gateway-like containers found on this node. Install a fresh gateway instead.</p>
          </div>
          <div v-else class="form-group">
            <label class="form-label">Gateway container</label>
            <label v-for="ct in gwCandidates" :key="ct.id" class="gw-cand">
              <input type="radio" :value="ct.id" v-model="gwCandidate" />
              <div>
                <div class="gw-cand-name">{{ ct.name }} <span class="badge" :class="ct.state === 'running' ? 'badge-success' : 'badge-muted'">{{ ct.state }}</span></div>
                <div class="text-muted" style="font-size: 12px"><code>{{ ct.image }}</code></div>
              </div>
            </label>
          </div>
        </div>
        <div class="modal-footer">
          <button type="button" class="btn btn-secondary" @click="showImportGw = false">Cancel</button>
          <button type="button" class="btn btn-primary" :disabled="gwImporting || gwCandidates.length === 0 || !gwCandidate" @click="importGateway">
            {{ gwImporting ? 'Importing…' : 'Import gateway' }}
          </button>
        </div>
      </AppModal>
    </Teleport>

    <Teleport to="body">
      <AppModal v-if="regenToken" @close="regenToken = null">
        <div class="modal-header">
          <h3>New join token</h3>
          <button class="btn-icon btn-icon-muted" aria-label="Close" @click="regenToken = null"><span class="mdi mdi-close"></span></button>
        </div>
        <div class="modal-body">
          <div class="app-banner app-banner--warning">
            <span class="mdi mdi-alert-outline app-banner-icon"></span>
            <div class="app-banner-content">
              <p class="app-banner-title">Copy now</p>
              <p class="app-banner-text">The old token is invalid. Update the agent's MIABI_NODE_TOKEN.</p>
            </div>
          </div>
          <div class="code-block" style="margin-top: 14px">{{ regenToken }}</div>
          <template v-if="regenCommand">
            <p class="text-muted" style="font-size: 13px; margin: 14px 0 8px">Or re-run the agent on the node host with the new token:</p>
            <pre class="code-block cmd">{{ regenCommand }}</pre>
          </template>
        </div>
        <div class="modal-footer">
          <button type="button" class="btn btn-secondary" @click="copy(regenToken!)">Copy token</button>
          <button v-if="regenCommand" type="button" class="btn btn-secondary" @click="copy(regenCommand)">Copy command</button>
          <button type="button" class="btn btn-primary" @click="regenToken = null">Done</button>
        </div>
      </AppModal>
    </Teleport>

    <Teleport to="body">
      <AppModal v-if="joinCmd" max-width="680px" @close="joinCmd = null">
        <div class="modal-header">
          <h3>{{ joinCmd.upgrade ? 'Upgrade the agent' : 'Agent join command' }}</h3>
          <button class="btn-icon btn-icon-muted" aria-label="Close" @click="joinCmd = null"><span class="mdi mdi-close"></span></button>
        </div>
        <div class="modal-body">
          <p class="text-muted" style="font-size: 13px; margin-bottom: 10px">{{ joinCmd.upgrade ? 'Run this on the node host to replace the running agent with a newer one.' : 'Run this on the node host to start the agent and connect it to this manager.' }}</p>
          <pre class="code-block cmd">{{ joinCmd.command }}</pre>
          <p class="text-muted" style="font-size: 12px; margin-top: 10px"><span class="mdi mdi-information-outline"></span> {{ joinCmd.hint }}</p>
          <p class="text-muted" style="font-size: 12px; margin-top: 6px">
            Running the agent with plain Docker?
            <a href="https://docs.miabi.io/docs/nodes/agent#other-install-methods" target="_blank" rel="noopener">Other install methods</a>
          </p>
        </div>
        <div class="modal-footer">
          <button type="button" class="btn btn-secondary" @click="copy(joinCmd.command)">Copy</button>
          <button type="button" class="btn btn-primary" @click="joinCmd = null">Done</button>
        </div>
      </AppModal>
    </Teleport>

    <!-- Swarm never moves tasks back after drain; reactivating only makes the node eligible, leaving the cluster lopsided. -->
    <ConfirmDialog
      :open="showDrain"
      title="Drain this node?"
      message="Its app replicas and Swarm tasks move to other nodes, each one after its replacement is running. Single containers, databases and volumes stay. The node takes no new work until you uncordon it."
      confirm-label="Drain"
      cancel-label="Cancel"
      variant="primary"
      @confirm="drain"
      @cancel="showDrain = false"
    />
    <ConfirmDialog
      :open="!!pendingDrain"
      :title="`Drain ${pendingDrain?.hostname || 'node'}?`"
      :message="$t('confirm.message.nodeDetail.swarmReschedulesThisNode')"
      :confirm-label="$t('action.drainNode')"
      variant="danger"
      :busy="availBusy === pendingDrain?.id"
      @confirm="confirmDrain"
      @cancel="pendingDrain = null"
    />

    <ConfirmDialog
      :open="showTeardown"
      :title="$t('confirm.title.tearDownGateway')"
      :message="$t('confirm.message.nodeDetail.removeTheGomaGateway')"
      :confirm-label="$t('action.teardown')"
      variant="danger"
      :busy="gwBusy"
      @confirm="teardownGateway"
      @cancel="showTeardown = false"
    />

    <ConfirmDialog
      :open="showDelete"
      :title="$t('confirm.title.removeNode')"
      :message="$t('confirm.message.nodeDetail.removeNodeNameIts', { name: node?.name })"
      :confirm-label="$t('action.remove')"
      variant="danger"
      :busy="deleting"
      @confirm="confirmDelete"
      @cancel="showDelete = false"
    />

    <ConfirmDialog
      :open="!!toRemoveContainer"
      :title="$t('confirm.title.removeContainer')"
      :message="$t('confirm.message.nodeDetail.removeContainerToremovecontainerThis', { toRemoveContainer: toRemoveContainer ? cname(toRemoveContainer) : '' })"
      :confirm-label="$t('action.remove')"
      variant="danger"
      @confirm="removeContainer"
      @cancel="toRemoveContainer = null"
    />
  </div>
</template>

<style scoped>
.live-chip { display: inline-flex; align-items: center; gap: 5px; margin-left: 8px; font-size: 11px; font-weight: 400; vertical-align: middle; color: var(--text-muted); }
.live-dot { width: 6px; height: 6px; border-radius: 50%; background: var(--success, #22c55e); }
.live-chip--off .live-dot { background: var(--text-muted); }

.text-muted { color: var(--text-muted); }
.label-row { display: inline-flex; align-items: center; gap: 6px; }
.page-header { gap: 16px; }
.page-header > div:first-child { min-width: 240px; }
.header-actions { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 8px; }
.conn-note {
  display: flex; align-items: flex-start; gap: 8px;
  font-size: 13px; color: var(--text-muted);
  background: var(--surface-2, rgba(127, 127, 127, 0.08));
  border-radius: 8px; padding: 10px 12px;
}
.conn-note .mdi { margin-top: 1px; }
.conn-warning {
  display: flex; align-items: flex-start; gap: 10px;
  font-size: 13px; line-height: 1.5;
  color: var(--warning-text, #92400e);
  background: var(--warning-bg, rgba(245, 158, 11, 0.12));
  border: 1px solid var(--warning-border, rgba(245, 158, 11, 0.35));
  border-radius: 8px; padding: 12px 14px; margin-bottom: 16px;
}
.conn-warning .mdi { font-size: 18px; margin-top: 1px; flex-shrink: 0; }
.conn-impact { display: flex; align-items: center; gap: 6px; margin-top: 8px; font-size: 12.5px; }
.conn-impact .mdi { font-size: 15px; }
.conn-ack {
  display: flex; align-items: flex-start; gap: 8px;
  font-size: 13px; margin-top: 4px; cursor: pointer;
}
.conn-ack input { margin-top: 2px; }
.node-handle {
  margin-left: 10px; padding: 2px 8px; border-radius: 6px; vertical-align: middle;
  border: 1px solid var(--border-primary); background: var(--bg-tertiary);
  font-size: 13px; font-weight: 500; color: var(--text-muted);
}
.back-link { display: inline-flex; align-items: center; gap: 4px; color: var(--text-muted); font-size: 13px; text-decoration: none; margin-bottom: 4px; }
.back-link:hover { color: var(--text); }

/* Status hero */
.hero {
  display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap;
  gap: 20px; padding: 20px 24px; margin-bottom: 20px;
}
.hero-status { display: flex; align-items: center; gap: 14px; }
.hero-badge {
  width: 46px; height: 46px; border-radius: 50%;
  display: inline-flex; align-items: center; justify-content: center; font-size: 26px;
}
.hero-badge.is-up { background: var(--success-50); color: var(--success-600); }
.hero-badge.is-down { background: var(--danger-50); color: var(--danger-600); }
.hero-title { font-size: 17px; font-weight: 700; color: var(--text-primary); }
.hero-chips { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 6px; }
.chip {
  display: inline-flex; align-items: center; gap: 4px;
  padding: 2px 9px; border-radius: 9999px; font-size: 12px; font-weight: 500;
  background: var(--bg-tertiary); color: var(--text-secondary);
}
.chip .mdi { font-size: 13px; }
.chip-ok { background: var(--success-50); color: var(--success-600); }
.chip-info { background: var(--primary-50); color: var(--primary-600); }
.chip-warn { background: var(--warning-50); color: var(--warning-600); }
.hero-meta { display: flex; gap: 28px; flex-wrap: wrap; }
.hero-stat { display: flex; flex-direction: column; }
.hero-stat-label { font-size: 12px; color: var(--text-muted); }
.engine-warning { align-self: flex-start; margin-top: 4px; }
.hero-stat-value { font-size: 18px; font-weight: 700; color: var(--text-primary); font-variant-numeric: tabular-nums; }
.hero-stat-value small { font-size: 12px; font-weight: 500; color: var(--text-muted); }

.section-title {
  font-size: 13px; font-weight: 600; text-transform: uppercase; letter-spacing: 0.04em;
  color: var(--text-muted); margin: 0 0 12px; padding-top: 4px;
}

/* Workload utilization */
.stat-total { font-size: 16px; font-weight: 600; color: var(--text-muted); }
.usage-bar { height: 6px; border-radius: 9999px; background: var(--bg-tertiary); overflow: hidden; margin: 10px 0 6px; }
.usage-fill { height: 100%; border-radius: 9999px; background: var(--success-500); transition: width 0.4s ease; }
.usage-fill-warn { background: var(--warning-500); }
.class-capacity { min-width: 180px; }

/* Node resource-usage card */
.usage-card { margin-bottom: 24px; }
.usage-metrics { display: grid; grid-template-columns: repeat(3, 1fr); gap: 24px; }
.usage-metric-head { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; }
.usage-metric-label { color: var(--text-muted); font-size: 13px; display: inline-flex; align-items: center; gap: 6px; }
.usage-metric-value { font-size: 18px; font-weight: 700; font-variant-numeric: tabular-nums; }
@media (max-width: 640px) { .usage-metrics { grid-template-columns: 1fr; } }

/* Details panel */
.details {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: 18px 24px;
}
.detail { display: flex; flex-direction: column; gap: 6px; min-width: 0; }
.detail > .text-muted { font-size: 11px; font-weight: 600; text-transform: uppercase; letter-spacing: 0.06em; }

/* Tighter stat cards so the workload cards fit on one row. */
.stats-grid { grid-template-columns: repeat(auto-fit, minmax(160px, 1fr)); margin-bottom: 24px; }
.stats-grid .stat-card { padding: 14px 16px; }
.stats-grid .stat-value { font-size: 22px; }
code { font-family: 'JetBrains Mono', monospace; font-size: 12px; background: var(--bg-tertiary); padding: 1px 6px; border-radius: 4px; }
/* Truncate long names/images; full value in the title tooltip. */
.trunc { max-width: 180px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.name-cell { display: flex; align-items: center; gap: 6px; }
.mono { font-family: 'JetBrains Mono', monospace; font-size: 12px; }
.ctable td, .ctable th { white-space: nowrap; }
.form-input-sm { padding: 4px 8px; font-size: 13px; }
.editor { width: 100%; font-family: 'JetBrains Mono', monospace; font-size: 13px; line-height: 1.5; white-space: pre; overflow-wrap: normal; overflow-x: auto; tab-size: 2; }
.code-block.cmd { white-space: pre-wrap; word-break: break-all; font-family: 'JetBrains Mono', monospace; font-size: 12.5px; line-height: 1.55; }
.gw-image { display: flex; align-items: center; gap: 8px; }
.gw-cand { display: flex; align-items: flex-start; gap: 10px; padding: 8px 10px; border: 1px solid var(--border-primary); border-radius: 8px; margin-bottom: 6px; cursor: pointer; }
.gw-cand input { margin-top: 3px; }
.gw-cand-name { font-size: 13px; display: flex; align-items: center; gap: 6px; }
.badge-muted { background: var(--bg-tertiary); color: var(--text-muted); }
.gw-image .form-input { flex: 1; min-width: 0; font-family: 'JetBrains Mono', monospace; font-size: 13px; }
.gw-meta { display: flex; flex-wrap: wrap; gap: 8px 16px; margin-bottom: 12px; }
.gw-meta-item { display: inline-flex; align-items: center; gap: 5px; font-size: 13px; color: var(--text-muted); }
.gw-stats { display: grid; grid-template-columns: repeat(auto-fit, minmax(130px, 1fr)); gap: 10px; margin-bottom: 14px; }
.gw-stat { display: flex; flex-direction: column; gap: 2px; padding: 10px 12px; background: var(--bg-tertiary); border-radius: 8px; }
.gw-stat-label { font-size: 12px; color: var(--text-muted); display: inline-flex; align-items: center; gap: 4px; }
.gw-stat-value { font-size: 18px; font-weight: 600; }
.gw-stat-sub { font-size: 11px; color: var(--text-muted); }

/* Safe-update progression */
.gw-drift { display: flex; gap: 8px; align-items: flex-start; padding: 10px 12px; margin-bottom: 12px; font-size: 13px; border-radius: 8px; background: color-mix(in srgb, var(--warning) 10%, transparent); border: 1px solid color-mix(in srgb, var(--warning) 40%, transparent); }
.gw-drift .mdi { color: var(--warning); font-size: 16px; line-height: 1.3; }
.gw-update { padding: 12px 14px; margin-bottom: 14px; background: var(--bg-tertiary); border: 1px solid var(--border-primary); border-radius: 8px; }
.upgrade-steps { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 2px; }
.upgrade-step { display: flex; align-items: center; gap: 10px; padding: 5px 0; font-size: 14px; color: var(--text-muted); }
.upgrade-step-mark { font-size: 18px; line-height: 1; display: inline-flex; }
.upgrade-step.is-done { color: var(--text-primary); }
.upgrade-step.is-done .upgrade-step-mark { color: var(--success-600, #16a34a); }
.upgrade-step.is-current { color: var(--text-primary); font-weight: 600; }
.upgrade-step.is-current .upgrade-step-mark { color: var(--primary-600, #2563eb); }
.upgrade-step.is-todo { opacity: 0.6; }
.gw-update-fail { display: flex; gap: 10px; align-items: flex-start; color: var(--danger-700, #b91c1c); }
.gw-update-fail .mdi { font-size: 20px; line-height: 1.2; }

.avail-select {
  font-size: 12px;
  padding: 2px 4px;
  border: 1px solid var(--border);
  border-radius: 4px;
  background: transparent;
  color: inherit;
}
.text-bad {
  color: var(--danger, #b91c1c);
}
.mono {
  font-family: var(--font-mono, monospace);
}

.agent-upgrade-link {
  margin-left: 8px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--primary, #3182ce);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
}
.agent-upgrade-link:hover {
  text-decoration: underline;
}
</style>
