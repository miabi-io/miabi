<script setup lang="ts">
import { serviceReplicas } from '@/utils/replicas'
import { useI18n } from 'vue-i18n'
import { ref, computed, watch } from 'vue'
import { storeToRefs } from 'pinia'
import { useRoute, useRouter } from 'vue-router'
import { useWorkspaceStore } from '@/stores/workspace'
import { useNotificationStore } from '@/stores/notification'
import { appApi } from '@/api/apps'
import { usageApi } from '@/api/resources'
import { registryApi } from '@/api/registries'
import { gitRepositoryApi, type GitInspectResult } from '@/api/gitRepositories'
import { networkApi } from '@/api/networks'
import { stackApi } from '@/api/stacks'
import { locationApi, type Location } from '@/api/locations'
import type { Application, Registry, GitRepository, Network, Stack, AppPort, BuildMethod, RuntimeKind } from '@/api/types'
import { apiErrorMessage } from '@/api/client'
import { gitUrlKey, looksLikeRepoUrl } from '@/utils/gitUrl'
import { appStatus, statusBadge } from '@/views/dashboard/format'
import LocationPicker from '@/components/LocationPicker.vue'
import AppModal from '@/components/AppModal.vue'
import BuildOptionsFields, { type BuildOptions } from '@/components/BuildOptionsFields.vue'
import { buildOptionsInput, emptyBuildOptions } from '@/utils/buildOptions'
import { useListSort } from '@/composables/useListSort'
import { statusRank, timeValue } from '@/utils/listSort'
import { relativeTime } from '@/utils/time'
import { usePinStore } from '@/stores/pins'
import SortHeader from '@/components/SortHeader.vue'
import PinButton from '@/components/PinButton.vue'

const ws = useWorkspaceStore()
const { t } = useI18n()
const notify = useNotificationStore()
const router = useRouter()
const route = useRoute()
const { currentWorkspaceId } = storeToRefs(ws)

const apps = ref<Application[]>([])
const search = ref('')
// Client-side filter (the list isn't paginated) over name, slug, image/repo, node.
const filteredApps = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return apps.value
  return apps.value.filter((a) =>
    a.name.toLowerCase().includes(q) ||
    (a.display_name || '').toLowerCase().includes(q) ||
    (a.image || '').toLowerCase().includes(q) ||
    (a.git_repo || '').toLowerCase().includes(q) ||
    (a.server_name || '').toLowerCase().includes(q),
  )
})
const pins = usePinStore()
watch(currentWorkspaceId, (id) => { void pins.load(id) }, { immediate: true })

const liveStatus = (a: Application) => appStatus(a.status, a.live?.status)
const sorter = useListSort(filteredApps, {
  list: 'apps',
  defaultSort: 'name',
  descFirst: ['last_deployed_at', 'created_at'],
  columns: {
    name: (a) => a.display_name || a.name,
    node: (a) => a.server_name,
    status: (a) => statusRank(liveStatus(a)),
    last_deployed_at: (a) => timeValue(a.last_deployed_at),
    created_at: (a) => timeValue(a.created_at),
  },
  pinned: (a) => pins.isPinned('application', a.id),
  tiebreak: (a) => a.name,
})

type GroupBy = 'none' | 'stack' | 'status'
const GROUP_KEY = 'miabi.group.apps'
const COLLAPSED_KEY = 'miabi.group.apps.collapsed'
function readJSON<T>(key: string, fallback: T): T {
  try { return JSON.parse(localStorage.getItem(key) ?? '') as T } catch { return fallback }
}
const groupBy = ref<GroupBy>(['stack', 'status'].includes(readJSON(GROUP_KEY, 'none')) ? readJSON<GroupBy>(GROUP_KEY, 'none') : 'none')
const collapsed = ref(new Set<string>(readJSON<string[]>(COLLAPSED_KEY, [])))
watch(groupBy, (g) => { try { localStorage.setItem(GROUP_KEY, JSON.stringify(g)) } catch { /* the choice lasts for this visit */ } })
function toggleGroup(key: string) {
  const next = new Set(collapsed.value)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  collapsed.value = next
  try { localStorage.setItem(COLLAPSED_KEY, JSON.stringify([...next])) } catch { /* the choice lasts for this visit */ }
}

const STATUS_GROUPS = ['failing', 'busy', 'stopped', 'running'] as const
interface AppGroup { key: string; label: string; apps: Application[] }
const groups = computed<AppGroup[]>(() => {
  const list = sorter.sorted.value
  if (groupBy.value === 'none') return [{ key: 'all', label: '', apps: list }]
  if (groupBy.value === 'status') {
    return STATUS_GROUPS
      .map((g, rank) => ({ key: `status:${g}`, label: t(`apps.group.status.${g}`), apps: list.filter((a) => statusRank(liveStatus(a)) === rank) }))
      .filter((g) => g.apps.length > 0)
  }
  const byStack = new Map<number, Application[]>()
  const loose: Application[] = []
  for (const a of list) {
    if (a.stack_id) byStack.set(a.stack_id, [...(byStack.get(a.stack_id) ?? []), a])
    else loose.push(a)
  }
  const named = [...byStack.entries()].map(([id, apps]) => {
    const st = stacks.value.find((x) => x.id === id)
    return { key: `stack:${id}`, label: st ? (st.display_name || st.name) : t('apps.group.unknownStack', { id }), apps }
  }).sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true, sensitivity: 'base' }))
  return loose.length ? [...named, { key: 'stack:none', label: t('apps.group.noStack'), apps: loose }] : named
})

const registries = ref<Registry[]>([])
const gitRepos = ref<GitRepository[]>([])
const networks = ref<Network[]>([])
const stacks = ref<Stack[]>([])
const loading = ref(false)
const showCreate = ref(false)
const creating = ref(false)
// Whether any location the workspace may use runs a swarm; the fallback when locations cannot be read.
const anySwarm = ref(false)
const servicePlanAllowed = ref(true)
const planResources = ref({ required: false, cpuRequired: false, cpuMillicores: 0, memoryMB: 0 })
const locations = ref<Location[]>([])

interface AppForm {
  name: string
  node: string
  location: string
  source_type: 'image' | 'git'
  image: string
  tag: string
  git_repo: string
  git_ref: string
  build_method: BuildMethod
  builder: string
  build: BuildOptions
  registry_id: number | null
  git_repository_id: number | null
  stack_id: number | null
  network_ids: number[]
  ports: AppPort[]
  runtime_kind: RuntimeKind
  replicas: number
  // Only meaningful for the service runtime, where the scheduler rather than server_id decides placement.
  placement_constraints: string[]
  // Only offered once a probe has actually found .miabi/pipeline.yaml.
  use_pipeline: boolean
  // Deploy straight after creating, so the first release needs no second trip.
  // Only asked for when the plan requires limits; prefilled with its defaults.
  cpu_cores: number
  memory_mb: number
}
function emptyForm(): AppForm {
  return { name: '', node: '', location: '', source_type: 'image', image: '', tag: '', git_repo: '', git_ref: '', build_method: 'auto', builder: '', build: emptyBuildOptions(), registry_id: null, git_repository_id: null, stack_id: null, network_ids: [], ports: [{ container_port: 8080, protocol: 'tcp', scheme: 'http', name: '' }], runtime_kind: 'container', replicas: 1, placement_constraints: [], use_pipeline: true, cpu_cores: 0, memory_mb: 0 }
}

// Probing is a server-side depth-1 clone, so it runs only once the input settles on a whole repository URL.
const INSPECT_DEBOUNCE_MS = 800
const inspecting = ref(false)
const inspected = ref<GitInspectResult | null>(null)
const inspectError = ref('')
// Ports the form took from the Dockerfile; a later probe may replace them, but never ports the user typed.
const portsFromDockerfile = ref('')
const portsKey = () => JSON.stringify(form.value.ports.map((p) => [p.container_port, p.protocol, p.scheme, p.name]))
const defaultPortsKey = JSON.stringify([[8080, 'tcp', 'http', '']])
function adoptExposedPorts(exposed: GitInspectResult['exposed_ports']) {
  const current = portsKey()
  if (!exposed?.length || (current !== defaultPortsKey && current !== portsFromDockerfile.value)) return
  form.value.ports = exposed.map((p) => ({ container_port: p.port, protocol: p.protocol, scheme: 'http' as const, name: '' }))
  portsFromDockerfile.value = portsKey()
}
// What the current result (or error) was probed for, so an unchanged input is never re-probed.
let inspectedKey = ''
// Bumped on every probe and reset, so a response for input that has since changed is dropped.
let inspectSeq = 0
let inspectTimer: ReturnType<typeof setTimeout> | undefined

// A picked repository supplies the URL, so the typed one is ignored then.
function repoUrlInput() {
  return form.value.git_repository_id ? '' : form.value.git_repo.trim()
}

function inspectKey() {
  const b = form.value.build
  return `${form.value.git_repository_id ?? ''}|${repoUrlInput()}|${form.value.git_ref.trim()}|${b.source_path.trim()}|${b.dockerfile.trim()}`
}

/** Reset the probe whenever the thing being probed changes. */
function resetInspection() {
  clearTimeout(inspectTimer)
  inspectSeq++
  inspecting.value = false
  inspected.value = null
  inspectError.value = ''
  inspectedKey = ''
}

/** A short human summary of when the discovered pipeline runs. */
const pipelineTriggerLabel = computed(() => {
  const r = inspected.value
  if (!r?.has_pipeline) return ''
  const parts: string[] = []
  if (r.triggers_push) {
    parts.push(r.push_branches?.length ? t('apps.trigger.pushTo', { branches: r.push_branches.join(', ') }) : t('apps.trigger.anyPush'))
  }
  if (r.schedule) parts.push(t('apps.trigger.schedule', { schedule: r.schedule }))
  if (!parts.length) parts.push(t('apps.trigger.onDeploy'))
  return parts.join(' · ')
})
// The service runtime needs a swarm in the location the app will land in, not merely somewhere.
const clusterEnabled = computed(() => {
  if (!servicePlanAllowed.value) return false
  const selected = locations.value.find((l) => (form.value.location ? l.name === form.value.location : l.default))
  return selected ? !!selected.swarm : anySwarm.value
})
watch(clusterEnabled, (on) => {
  if (!on && form.value.runtime_kind === 'service') form.value.runtime_kind = 'container'
})
const isService = computed(() => clusterEnabled.value && form.value.runtime_kind === 'service')
function addPort() {
  form.value.ports.push({ container_port: 0, protocol: 'tcp', scheme: 'http', name: '' })
}
function removePort(i: number) {
  form.value.ports.splice(i, 1)
}
// Unmarked, the server takes the first port, so the radio shows that default.
function isPrimaryPort(i: number) {
  const marked = form.value.ports.findIndex((p) => p.primary)
  return marked === -1 ? i === 0 : marked === i
}
function setPrimaryPort(i: number) {
  form.value.ports.forEach((p, j) => { p.primary = j === i })
}
const form = ref<AppForm>(emptyForm())

const canInspect = computed(
  () => form.value.source_type === 'git' && (!!repoUrlInput() || !!form.value.git_repository_id),
)
const canAutoInspect = computed(
  () => showCreate.value && canInspect.value && (!!form.value.git_repository_id || looksLikeRepoUrl(repoUrlInput())),
)

watch(
  () => [showCreate.value, form.value.source_type, form.value.git_repository_id, form.value.git_repo, form.value.git_ref,
    form.value.build.source_path, form.value.build.dockerfile] as const,
  (now, before) => {
    clearTimeout(inspectTimer)
    if (inspectKey() === inspectedKey) return
    resetInspection()
    if (!canAutoInspect.value) return
    // Picking a saved repository is a single deliberate choice; typing waits for a pause.
    const pickedSaved = !!now[2] && now[2] !== before?.[2]
    inspectTimer = setTimeout(inspectRepo, pickedSaved ? 0 : INSPECT_DEBOUNCE_MS)
  },
)

async function inspectRepo() {
  clearTimeout(inspectTimer)
  if (!currentWorkspaceId.value || !canInspect.value) return
  const seq = ++inspectSeq
  const key = inspectKey()
  inspecting.value = true
  inspectError.value = ''
  inspected.value = null
  try {
    const result = (
      await gitRepositoryApi.inspect(currentWorkspaceId.value, {
        git_repo: repoUrlInput() || undefined,
        git_ref: form.value.git_ref.trim() || undefined,
        git_repository_id: form.value.git_repository_id,
        source_path: form.value.build.source_path.trim() || undefined,
        dockerfile: form.value.build_method === 'buildpack' ? undefined : form.value.build.dockerfile.trim() || undefined,
      })
    ).data.data ?? null
    if (seq !== inspectSeq) return
    inspected.value = result
    inspectedKey = key
    // Default from the probe so the create call never claims a pipeline it didn't see.
    form.value.use_pipeline = result?.has_pipeline === true
    adoptExposedPorts(result?.exposed_ports)
  } catch (e) {
    if (seq !== inspectSeq) return
    inspectError.value = apiErrorMessage(e, t('apps.form.inspectFailed'))
    // An error is a result too: don't re-probe the same input until it changes.
    inspectedKey = key
  } finally {
    if (seq === inspectSeq) inspecting.value = false
  }
}
async function load(id: number | null) {
  apps.value = []
  if (!id) return
  loading.value = true
  try {
    apps.value = (await appApi.list(id)).data.data ?? []
    void loadLive(id)
    registries.value = (await registryApi.list(id)).data.data ?? []
    gitRepos.value = (await gitRepositoryApi.list(id)).data.data ?? []
    networks.value = (await networkApi.list(id)).data.data ?? []
    stacks.value = (await stackApi.list(id)).data.data ?? []
    // From workspace usage capabilities (readable by any member), not the admin-only cluster status.
    try {
      const usage = (await usageApi.get(id)).data.data
      const caps = usage?.capabilities
      planResources.value = {
        required: usage?.enforced === true && usage.limits?.require_resource_limits === true,
        cpuRequired: usage?.enforced === true && usage.limits?.require_resource_limits === true && (usage.limits?.max_cpu_cores ?? 0) >= 0,
        cpuMillicores: usage?.limits?.default_cpu_millicores ?? 0,
        memoryMB: usage?.limits?.default_memory_mb ?? 0,
      }
      anySwarm.value = caps?.cluster_enabled === true
      servicePlanAllowed.value = caps?.service_runtime === true || !anySwarm.value
    } catch {
      anySwarm.value = false
    }
    try { locations.value = (await locationApi.list(id)).data.data?.locations ?? [] } catch { locations.value = [] }
  } catch (e) {
    notify.apiError(e)
  } finally {
    loading.value = false
  }
  openCreateFromLink()
}
watch(currentWorkspaceId, load, { immediate: true })

// Second pass so a slow node delays only the status column, never the list itself.
async function loadLive(id: number) {
  try {
    const live = (await appApi.list(id, { live: true })).data.data ?? []
    if (currentWorkspaceId.value !== id) return
    const byId = new Map(live.map((a) => [a.id, a.live]))
    apps.value = apps.value.map((a) => {
      const l = byId.get(a.id)
      if (!l || l.status === 'unknown') return a
      return a.runtime_kind === 'service' ? { ...a, live: l, running_replicas: l.ready, desired_replicas: l.desired } : { ...a, live: l }
    })
  } catch {
    // The stored status stays on screen; the detail page shows the live one.
  }
}

// ?new=1 (the Dashboard's New application) opens the form at once; with no app yet, the empty state still offers the marketplace.
function openCreateFromLink() {
  if (route.query.new !== '1') return
  const { new: _, ...rest } = route.query
  void router.replace({ query: rest })
  if (ws.canEdit && apps.value.length > 0) openCreate()
}

function toggleNetwork(id: number, on: boolean) {
  const ids = form.value.network_ids.filter((x) => x !== id)
  form.value.network_ids = on ? [...ids, id] : ids
}

function openCreate() {
  form.value = emptyForm()
  // Mirrors the backend's cluster-mode default.
  if (clusterEnabled.value) form.value.runtime_kind = 'service'
  form.value.cpu_cores = planResources.value.cpuMillicores / 1000
  form.value.memory_mb = planResources.value.memoryMB
  portsFromDockerfile.value = ''
  showCreate.value = true
}

async function create() {
  if (!currentWorkspaceId.value) return
  creating.value = true
  try {
    const isImage = form.value.source_type === 'image'
    const created = (await appApi.create(currentWorkspaceId.value, {
      display_name: form.value.name.trim(),
      node: form.value.node || undefined,
      location: form.value.location || undefined,
      source_type: form.value.source_type,
      image: isImage ? form.value.image.trim() : undefined,
      tag: isImage ? form.value.tag.trim() || undefined : undefined,
      git_repo: !isImage ? repoUrlInput() || undefined : undefined,
      git_ref: !isImage ? form.value.git_ref.trim() || undefined : undefined,
      build_method: !isImage ? form.value.build_method : undefined,
      builder: !isImage && form.value.build_method !== 'dockerfile' ? form.value.builder.trim() || undefined : undefined,
      registry_id: isImage ? form.value.registry_id : null,
      git_repository_id: !isImage ? form.value.git_repository_id : null,
      ...(!isImage ? buildOptionsInput(form.value.build, form.value.build_method) : {}),
      // Asking for a pipeline that isn't there just produces a warning on the app's timeline.
      use_pipeline: !isImage && form.value.use_pipeline && inspected.value?.has_pipeline === true,
      stack_id: form.value.stack_id,
      network_ids: form.value.network_ids,
      ports: form.value.ports.filter((p) => p.container_port > 0),
      // Omitted when hidden so the backend's cluster-mode default applies, self-healing if the UI misread cluster state.
      runtime_kind: clusterEnabled.value ? form.value.runtime_kind : undefined,
      replicas: isService.value ? Math.max(1, form.value.replicas) : undefined,
      placement_constraints: isService.value && form.value.placement_constraints.length ? form.value.placement_constraints : undefined,
      // Omitted otherwise: the server fills the plan's defaults itself.
      ...(planResources.value.required ? {
        nano_cpus: Math.max(0, Math.round((form.value.cpu_cores || 0) * 1e9)),
        memory_bytes: Math.max(0, Math.round((form.value.memory_mb || 0) * 1024 * 1024)),
      } : {}),
    })).data.data
    showCreate.value = false
    notify.success(t('apps.created'))
    void router.push({ name: 'app-detail', params: { id: created.id } })
  } catch (e) {
    notify.apiError(e, t('apps.createFailed'))
  } finally {
    creating.value = false
  }
}

const selectedRepo = computed(() => gitRepos.value.find((r) => r.id === form.value.git_repository_id) ?? null)
// The typed URL may already belong to a repository, which the server would attach instead of creating one.
const typedRepoMatch = computed(() => {
  const key = gitUrlKey(repoUrlInput())
  return key ? gitRepos.value.find((r) => gitUrlKey(r.url) === key) ?? null : null
})


function formatCreated(ts?: string) {
  if (!ts) return '—'
  return new Date(ts).toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' })
}
</script>

<template>
  <div>
    <div class="page-header">
      <div>
        <h1>{{ $t('nav.deploy.applications') }}</h1>
        <p class="subtitle">{{ $t('apps.subtitle', { context: ws.contextLabel }) }}</p>
      </div>
      <!-- The empty state carries its own create and marketplace choices, so the header button would repeat one of them. -->
      <button v-if="ws.canEdit && apps.length > 0" class="btn btn-primary" @click="openCreate">
        <span class="mdi mdi-plus"></span> {{ $t('dashboard.newApplication') }}
      </button>
    </div>

    <div class="card">
      <div v-if="loading && apps.length === 0" class="card-body"><span class="spinner"></span></div>
      <div v-else-if="apps.length === 0" class="empty-state">
        <span class="mdi mdi-cube-outline" style="font-size: 44px; color: var(--text-muted)"></span>
        <h3>{{ $t('dashboard.apps.empty') }}</h3>
        <p>{{ $t('apps.emptyHint') }}</p>
        <div class="empty-actions mt-4">
          <button v-if="ws.canEdit" class="btn btn-primary" @click="openCreate">{{ $t('apps.deployFirst') }}</button>
          <button class="btn btn-secondary" @click="router.push({ name: 'marketplace' })">
            <span class="mdi mdi-storefront-outline"></span> {{ $t('apps.browseMarketplace') }}
          </button>
        </div>
      </div>
      <template v-else>
        <div class="card-body toolbar">
          <div class="search">
            <span class="mdi mdi-magnify"></span>
            <input v-model="search" class="form-input" type="search" :aria-label="$t('apps.searchLabel')" :placeholder="$t('apps.searchPlaceholder')" />
          </div>
          <label class="group-by text-sm">
            <span class="text-muted">{{ $t('apps.group.label') }}</span>
            <select v-model="groupBy" class="form-input form-input-sm">
              <option value="none">{{ $t('apps.group.none') }}</option>
              <option value="stack">{{ $t('apps.group.stack') }}</option>
              <option value="status">{{ $t('apps.group.statusOption') }}</option>
            </select>
          </label>
          <span class="text-muted text-sm">{{ $t('apps.countOf', { n: filteredApps.length, total: apps.length }) }}</span>
        </div>
        <div v-if="filteredApps.length === 0" class="empty-state" style="padding: 40px">
          <span class="mdi mdi-magnify" style="font-size: 36px; color: var(--text-muted)"></span>
          <p>{{ $t('apps.noMatch', { search }) }}</p>
        </div>
        <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <SortHeader :sorter="sorter" column="name" :label="$t('dashboard.col.application')" />
              <th>{{ $t('apps.col.source') }}</th>
              <SortHeader :sorter="sorter" column="node" :label="$t('dashboard.col.node')" />
              <SortHeader :sorter="sorter" column="status" :label="$t('dashboard.col.status')" />
              <SortHeader :sorter="sorter" column="last_deployed_at" :label="$t('apps.col.lastDeployed')" />
              <SortHeader :sorter="sorter" column="created_at" :label="$t('dashboard.col.created')" align="right" />
            </tr>
          </thead>
          <tbody v-for="g in groups" :key="g.key">
            <tr v-if="groupBy !== 'none'" class="group-row">
              <td colspan="6">
                <button type="button" class="group-toggle" :aria-expanded="!collapsed.has(g.key)" @click="toggleGroup(g.key)">
                  <span class="mdi" :class="collapsed.has(g.key) ? 'mdi-chevron-right' : 'mdi-chevron-down'" aria-hidden="true"></span>
                  {{ g.label }} <span class="text-muted">· {{ g.apps.length }}</span>
                </button>
              </td>
            </tr>
            <template v-if="!collapsed.has(g.key) || groupBy === 'none'">
            <tr v-for="a in g.apps" :key="a.id" class="row-clickable" @click="router.push(`/apps/${a.id}`)">
              <td>
                <div class="cell-id">
                  <PinButton kind="application" :id="a.id" :name="a.display_name || a.name" />
                  <span class="avatar avatar-sm">{{ (a.display_name || a.name).charAt(0).toUpperCase() }}</span>
                  <span class="cell-text">
                    <span class="cell-title">{{ a.display_name || a.name }}</span>
                    <span class="cell-sub">{{ a.name }}</span>
                  </span>
                </div>
              </td>
              <td class="cell-sub">{{ a.source_type === 'git' ? a.git_repo : `${a.image}:${a.tag || 'latest'}` }}</td>
              <td class="cell-sub">
                <span v-if="serviceReplicas(a)" class="badge" :class="serviceReplicas(a)!.degraded ? 'badge-warning' : 'badge-neutral'" :title="$t('runtime.serviceTitle')">
                  <span class="mdi mdi-layers-triple-outline"></span> {{ $t('runtime.service') }} · {{ serviceReplicas(a)!.running ?? '' }}{{ serviceReplicas(a)!.running !== null ? '/' : '' }}{{ serviceReplicas(a)!.desired }}
                </span>
                <span v-else-if="a.server_name"><span class="mdi mdi-server-network"></span> {{ a.server_name }}</span>
                <span v-else>—</span>
              </td>
              <td><span class="badge badge-dot" :class="statusBadge(appStatus(a.status, a.live?.status))">{{ appStatus(a.status, a.live?.status) }}</span></td>
              <td class="cell-sub" :title="a.last_deployed_at ? new Date(a.last_deployed_at).toLocaleString() : undefined">{{ a.last_deployed_at ? relativeTime(a.last_deployed_at) : $t('apps.neverDeployed') }}</td>
              <td class="cell-sub text-right">{{ formatCreated(a.created_at) }}</td>
            </tr>
            </template>
          </tbody>
        </table>
        </div>
      </template>
    </div>

    <Teleport to="body">
      <AppModal v-if="showCreate" @close="showCreate = false">
        <div class="modal-header">
          <h3>{{ $t('dashboard.newApplication') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="showCreate = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="create">
          <div class="modal-body">
            <div class="form-group">
              <label class="form-label">{{ $t('apps.form.name') }}</label>
              <input v-model="form.name" class="form-input" :placeholder="$t('apps.form.namePlaceholder')" required autofocus />
            </div>
            <div v-if="planResources.required" class="form-row">
              <div class="form-group" style="flex: 1">
                <label class="form-label">{{ $t('appDetail.cpuLimitCores') }}</label>
                <input v-model.number="form.cpu_cores" type="number" min="0" step="0.1" class="form-input" :required="planResources.cpuRequired" />
              </div>
              <div class="form-group" style="flex: 1">
                <label class="form-label">{{ $t('appDetail.memoryLimitMb') }}</label>
                <input v-model.number="form.memory_mb" type="number" min="0" step="64" class="form-input" required />
              </div>
            </div>
            <p v-if="planResources.required" class="form-hint" style="margin-top: -8px">{{ $t(planResources.cpuRequired ? 'apps.form.resourcesRequired' : 'apps.form.memoryRequired') }}</p>
            <!-- Cluster runtime: only offered when cluster mode is enabled. -->
            <div v-if="clusterEnabled" class="form-row">
              <div class="form-group" style="flex: 2; margin-bottom: 0">
                <label class="form-label">{{ $t('apps.form.runtime') }}</label>
                <select v-model="form.runtime_kind" class="form-select">
                  <option value="container">{{ $t('apps.form.runtimeContainer') }}</option>
                  <option value="service">{{ $t('apps.form.runtimeService') }}</option>
                </select>
              </div>
              <div v-if="isService" class="form-group" style="flex: 1; margin-bottom: 0">
                <label class="form-label">{{ $t('apps.form.replicas') }}</label>
                <input v-model.number="form.replicas" type="number" min="1" class="form-input" placeholder="1" />
              </div>
            </div>
            <LocationPicker v-model="form.location" v-model:node-name="form.node" :node-hint="$t(isService ? 'apps.nodeHintService' : 'apps.nodeHintContainer')" />
            <p v-if="isService && form.node && form.replicas > 1" class="form-hint form-hint-warn">{{ $t('apps.nodeReplicasWarn', { n: form.replicas }) }}</p>
            <p v-if="isService" class="form-hint">
              {{ $t('apps.serviceHint', Math.max(1, form.replicas)) }}
            </p>
            <div class="form-group">
              <label class="form-label">{{ $t('apps.col.source') }}</label>
              <div class="tabs" style="margin-bottom: 0">
                <button type="button" class="tab" :class="{ active: form.source_type === 'image' }" @click="form.source_type = 'image'">{{ $t('apps.form.sourceImage') }}</button>
                <button type="button" class="tab" :class="{ active: form.source_type === 'git' }" @click="form.source_type = 'git'">{{ $t('apps.form.sourceGit') }}</button>
              </div>
            </div>
            <template v-if="form.source_type === 'image'">
              <div class="form-row">
                <div class="form-group" style="flex: 2; margin-bottom: 0">
                  <label class="form-label">{{ $t('apps.form.image') }}</label>
                  <input v-model="form.image" class="form-input" placeholder="ghcr.io/acme/web-api" required />
                </div>
                <div class="form-group" style="flex: 1; margin-bottom: 0">
                  <label class="form-label">{{ $t('apps.form.tag') }} <span class="text-muted">{{ $t('apps.form.optional') }}</span></label>
                  <input v-model="form.tag" class="form-input" placeholder="latest" />
                </div>
              </div>
              <p v-if="form.image.trim()" class="form-hint">{{ $t('apps.form.deploys') }} <code>{{ form.image.trim() }}:{{ form.tag || 'latest' }}</code></p>
              <div class="form-group">
                <label class="form-label">{{ $t('apps.form.registryCredential') }} <span class="text-muted">{{ $t('apps.form.forPrivate') }}</span></label>
                <select v-model="form.registry_id" class="form-select">
                  <option :value="null">{{ $t('apps.form.registryNone') }}</option>
                  <option v-for="r in registries" :key="r.id" :value="r.id">{{ r.name }} ({{ r.server }})</option>
                </select>
                <p v-if="registries.length === 0" class="form-hint">
                  <i18n-t keypath="apps.form.noRegistries" tag="span"><template #link><RouterLink to="/registries">{{ $t('nav.sources.registries') }}</RouterLink></template></i18n-t>
                </p>
              </div>
            </template>
            <template v-else>
              <div class="form-group">
                <label class="form-label">{{ $t('apps.form.repository') }}</label>
                <select v-model="form.git_repository_id" class="form-select">
                  <option :value="null">{{ $t('apps.form.enterUrl') }}</option>
                  <option v-for="r in gitRepos" :key="r.id" :value="r.id">{{ r.name }} — {{ r.url }}</option>
                </select>
                <p class="form-hint">
                  <template v-if="selectedRepo">{{ $t('apps.form.usesRepository', { url: selectedRepo.url }) }}</template>
                  <template v-else>{{ $t('apps.form.selectSaved') }}</template>
                  <RouterLink to="/git-repositories">{{ $t('apps.form.manageRepos') }}</RouterLink>
                </p>
              </div>
              <div v-if="!form.git_repository_id" class="form-group">
                <label class="form-label">{{ $t('apps.form.repositoryUrl') }}</label>
                <input v-model="form.git_repo" class="form-input" placeholder="https://github.com/user/repo" required />
                <p class="form-hint">
                  <template v-if="typedRepoMatch">{{ $t('apps.form.urlMatchesRepository', { name: typedRepoMatch.name }) }}</template>
                  <template v-else>{{ $t('apps.form.urlCreatesRepository') }}</template>
                </p>
              </div>
              <div class="form-group">
                <label class="form-label">{{ $t('apps.form.branch') }} <span class="text-muted">{{ $t('apps.form.optional') }}</span></label>
                <input v-model="form.git_ref" class="form-input" placeholder="main" />
              </div>
              <div class="form-group">
                <label class="form-label">{{ $t('apps.form.buildMethod') }}</label>
                <select v-model="form.build_method" class="form-select">
                  <option value="auto">{{ $t('apps.form.buildAuto') }}</option>
                  <option value="buildpack">{{ $t('apps.form.buildBuildpacks') }}</option>
                  <option value="dockerfile">{{ $t('apps.form.buildDockerfile') }}</option>
                </select>
                <p class="form-hint">
                  {{ $t('apps.form.buildAutoHint') }}
                </p>
              </div>
              <!-- Auto builds a found Dockerfile, so the Buildpacks builder would never be used. -->
              <div v-if="form.build_method !== 'dockerfile' && !(form.build_method === 'auto' && inspected?.has_dockerfile)" class="form-group">
                <label class="form-label">{{ $t('apps.form.builderImage') }} <span class="text-muted">{{ $t('apps.form.optionalAdvanced') }}</span></label>
                <input v-model="form.builder" class="form-input" placeholder="paketobuildpacks/builder-jammy-base" />
                <p class="form-hint">{{ $t('apps.form.builderHint') }}</p>
              </div>
              <BuildOptionsFields v-model="form.build" :method="form.build_method" />
              <div class="form-group">
                <label class="form-label">{{ $t('apps.form.repoContents') }}</label>
                <p v-if="inspecting" class="form-hint">
                  <span class="mdi mdi-loading mdi-spin"></span> {{ $t('apps.form.inspecting') }}
                </p>

                <div v-else-if="inspectError" class="inspect-error">
                  <p class="form-hint text-danger">
                    <span class="mdi mdi-alert-circle-outline"></span> {{ inspectError }}
                  </p>
                  <button type="button" class="btn btn-secondary btn-sm" @click="inspectRepo">
                    <span class="mdi mdi-refresh"></span> {{ $t('apps.form.inspectRetry') }}
                  </button>
                </div>

                <div v-else-if="inspected" class="inspect-result">
                  <!-- Found a usable pipeline: offer to adopt it. -->
                  <template v-if="inspected.has_pipeline">
                    <label class="inspect-toggle">
                      <input v-model="form.use_pipeline" type="checkbox" />
                      <span>
                        <strong>{{ $t('apps.form.usePipeline', { path: inspected.pipeline_path }) }}</strong>
                        <span class="text-muted"> — {{ $t('apps.form.runsWhen', { when: pipelineTriggerLabel }) }}</span>
                      </span>
                    </label>
                    <ol class="inspect-steps">
                      <li v-for="s in inspected.steps" :key="s.name">
                        <span class="step-name">{{ s.name }}</span>
                        <span class="text-muted">{{ s.uses ? $t('apps.form.builtIn', { uses: s.uses }) : s.image }}</span>
                        <span v-if="s.continue_on_error" class="badge badge-neutral">{{ $t('apps.form.continueOnError') }}</span>
                      </li>
                    </ol>
                    <p v-if="form.use_pipeline" class="form-hint">
                      {{ $t('apps.form.pipelineAdopted') }}
                    </p>
                    <p v-else class="form-hint">
                      {{ $t('apps.form.pipelineSkipped') }}
                    </p>
                  </template>

                  <!-- A pipeline file exists but is broken: say so rather than silently building. -->
                  <p v-else-if="inspected.pipeline_error" class="form-hint text-danger">
                    <span class="mdi mdi-alert-circle-outline"></span>
                    <i18n-t keypath="apps.form.pipelineInvalid" tag="span">
                      <template #file><code>{{ inspected.pipeline_path }}</code></template>
                      <template #error>{{ inspected.pipeline_error }}</template>
                    </i18n-t>
                  </p>

                  <p v-else class="form-hint">
                    <span class="mdi mdi-check"></span>
                    {{ inspected.has_dockerfile ? $t('apps.form.noPipelineDockerfile') : $t('apps.form.noPipelineBuildpacks') }}
                  </p>
                </div>

                <p v-else class="form-hint">
                  <i18n-t keypath="apps.form.inspectHint" tag="span"><template #file><code>.miabi/pipeline.yaml</code></template></i18n-t>
                </p>
              </div>
            </template>
            <div class="form-group">
              <label class="form-label">{{ $t('apps.form.containerPorts') }}</label>
              <p v-if="form.source_type === 'git' && portsFromDockerfile && portsKey() === portsFromDockerfile" class="form-hint" style="margin-top: 0">{{ $t('apps.form.portsFromDockerfile') }}</p>
              <div v-for="(p, i) in form.ports" :key="i" class="port-row">
                <input :value="p.container_port || ''" type="number" min="1" max="65535" class="form-input" :aria-label="$t('apps.form.containerPort')" placeholder="8080" style="flex: 1" @input="p.container_port = Number(($event.target as HTMLInputElement).value) || 0" />
                <select v-model="p.protocol" class="form-select" :aria-label="$t('apps.form.portProtocol')" style="width: 84px" @change="p.protocol === 'udp' && (p.scheme = 'http')">
                  <option value="tcp">TCP</option>
                  <option value="udp">UDP</option>
                </select>
                <select v-if="p.protocol !== 'udp'" v-model="p.scheme" class="form-select" :title="$t('apps.form.appProtocol')" :aria-label="$t('apps.form.appProtocol')" style="width: 96px">
                  <option value="http">http</option>
                  <option value="https">https</option>
                </select>
                <input v-model="p.name" class="form-input" :aria-label="$t('apps.form.portName')" :placeholder="$t('apps.form.portNamePlaceholder')" style="flex: 1" />
                <label v-if="form.ports.length > 1" class="checkbox-label port-primary">
                  <input type="radio" name="primary-port" :checked="isPrimaryPort(i)" @change="setPrimaryPort(i)" />{{ $t('apps.form.primaryPort') }}
                </label>
                <button type="button" class="btn-icon btn-icon-danger" :aria-label="$t('apps.form.removePort')" @click="removePort(i)"><span class="mdi mdi-close"></span></button>
              </div>
              <p v-if="form.ports.length > 1" class="form-hint">{{ $t('apps.form.primaryPortHint') }}</p>
              <button type="button" class="btn btn-ghost btn-sm" @click="addPort"><span class="mdi mdi-plus"></span> {{ $t('apps.form.addPort') }}</button>
            </div>
            <div v-if="networks.length" class="form-group">
              <label class="form-label">{{ $t('nav.networking.networks') }} <span class="text-muted">{{ $t('apps.form.defaultAttached') }}</span></label>
              <label v-for="n in networks" :key="n.id" class="checkbox-label">
                <input type="checkbox" :checked="n.is_default || form.network_ids.includes(n.id)" :disabled="n.is_default" @change="toggleNetwork(n.id, ($event.target as HTMLInputElement).checked)" />
                {{ n.name }} <span v-if="n.is_default" class="text-muted">{{ $t('apps.form.isDefault') }}</span>
              </label>
            </div>
            <div class="form-group" style="margin-bottom: 0">
              <label class="form-label">{{ $t('dashboard.col.stack') }} <span class="text-muted">{{ $t('apps.form.optional') }}</span></label>
              <select v-model="form.stack_id" class="form-select">
                <option :value="null">{{ $t('apps.form.none') }}</option>
                <option v-for="s in stacks" :key="s.id" :value="s.id">{{ s.name }}</option>
              </select>
              <p v-if="stacks.length === 0" class="form-hint">
                <i18n-t keypath="apps.form.noStacks" tag="span"><template #link><RouterLink to="/stacks">{{ $t('nav.deploy.stacks') }}</RouterLink></template></i18n-t>
              </p>
            </div>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showCreate = false">{{ $t('action.cancel') }}</button>
            <button type="submit" class="btn btn-primary" :disabled="creating || (form.source_type === 'git' && inspecting)">{{ creating ? $t('apps.creating') : $t('apps.createApplication') }}</button>
          </div>
        </form>
      </AppModal>
    </Teleport>
  </div>
</template>

<style scoped>
.subtitle { font-size: 13px; color: var(--text-muted); margin-top: 2px; }
.empty-actions { display: flex; gap: 10px; justify-content: center; flex-wrap: wrap; }
.toolbar { display: flex; align-items: center; justify-content: space-between; gap: 16px; }
.search { position: relative; flex: 1; max-width: 360px; }
.search .mdi { position: absolute; left: 10px; top: 50%; transform: translateY(-50%); color: var(--text-muted); pointer-events: none; }
.search .form-input { padding-left: 32px; }
.text-muted { color: var(--text-muted); }
.form-row { display: flex; gap: 12px; margin-bottom: 20px; }
.port-row { display: flex; gap: 8px; align-items: center; margin-bottom: 8px; }
.port-primary { margin: 0; white-space: nowrap; }
.form-hint code { background: var(--bg-tertiary); padding: 1px 6px; border-radius: 4px; font-size: 12px; color: var(--text-secondary); }
.text-danger { color: var(--danger, #dc2626); }
.inspect-error { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }
.inspect-error .form-hint { margin: 0; }
.inspect-result { margin-top: 10px; padding: 12px; border: 1px solid var(--border); border-radius: 8px; background: var(--bg-secondary); }
.inspect-toggle { display: flex; gap: 8px; align-items: flex-start; font-size: 13px; cursor: pointer; }
.inspect-toggle input { margin-top: 3px; flex-shrink: 0; }
.inspect-steps { margin: 10px 0 0; padding-left: 20px; font-size: 12px; display: flex; flex-direction: column; gap: 4px; }
.inspect-steps li { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; }
.inspect-steps .step-name { font-weight: 600; }
</style>
