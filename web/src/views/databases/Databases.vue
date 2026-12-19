<script setup lang="ts">
import { isOverlayNetwork } from '@/utils/dbReach'
import { useI18n } from 'vue-i18n'
import LocationPicker from '@/components/LocationPicker.vue'
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import { storeToRefs } from 'pinia'
import { useRouter } from 'vue-router'
import { useWorkspaceStore } from '@/stores/workspace'
import { useNotificationStore } from '@/stores/notification'
import { databaseApi, volumeApi } from '@/api/resources'
import type { DatabaseInstance, DatabaseSize, DatabaseSizeOffer, DBEngine, EngineDefault, DBStatus, StorageClassOption } from '@/api/types'
import AppModal from '@/components/AppModal.vue'
import SortHeader from '@/components/SortHeader.vue'
import PinButton from '@/components/PinButton.vue'
import { useListSort } from '@/composables/useListSort'
import { usePinStore } from '@/stores/pins'
import { statusRank, timeValue } from '@/utils/listSort'

const ws = useWorkspaceStore()
const { t } = useI18n()
const notify = useNotificationStore()
const router = useRouter()
const { currentWorkspaceId } = storeToRefs(ws)

const dbs = ref<DatabaseInstance[]>([])
const pins = usePinStore()
watch(currentWorkspaceId, (id) => { void pins.load(id) }, { immediate: true })
const sorter = useListSort(dbs, {
  list: 'databases',
  defaultSort: 'name',
  descFirst: ['size', 'created_at'],
  columns: {
    name: (d) => d.display_name || d.name,
    engine: (d) => `${d.engine} ${d.version ?? ''}`,
    node: (d) => d.server_name,
    size: (d) => d.size_bytes,
    status: (d) => statusRank(d.status),
    created_at: (d) => timeValue(d.created_at),
  },
  pinned: (d) => pins.isPinned('database', d.id),
  tiebreak: (d) => d.name,
})
const loading = ref(false) // first-load spinner only; background updates never toggle it
const showCreate = ref(false)
const creating = ref(false)
interface CreateForm {
  name: string; engine: DBEngine; version: string; node: string; location: string
  size_mb: number | null; memory_mb: number | null; cpu_cores: number | null; size: string
  storage_class: string
}
const emptyForm = (): CreateForm => ({ name: '', engine: 'postgres', version: '', node: '', location: '', size_mb: null, memory_mb: null, cpu_cores: null, size: '', storage_class: '' })

const sizeOffer = ref<DatabaseSizeOffer>({ sizes: [], bound: false })
const defaultSizeName = computed(() => sizeOffer.value.sizes.find((s) => s.id === sizeOffer.value.default_id)?.name ?? '')
async function loadSizes(id: number) {
  try {
    sizeOffer.value = (await databaseApi.sizes(id)).data.data ?? { sizes: [], bound: false }
  } catch {
    sizeOffer.value = { sizes: [], bound: false }
  }
}
function sizeLabel(s: DatabaseSize): string {
  return `${s.display_name || s.name} · ${t('db.cpuCount', { n: +(s.nano_cpus / 1e9).toFixed(2) })} · ${Math.round(s.memory_bytes / 1048576)} MB`
}
const form = ref<CreateForm>(emptyForm())

// Classes depend on the node, so they reload with the location; on failure the create uses the workspace default.
const storageClasses = ref<StorageClassOption[]>([])
// A shared class keeps the data reachable from every node, so a pin would only undo its failover.
const nodeLocal = computed(() => !storageClasses.value.find((c) => c.name === form.value.storage_class)?.shared)
async function loadStorageClasses() {
  if (!currentWorkspaceId.value) return
  try {
    const res = await volumeApi.storageClasses(currentWorkspaceId.value, form.value.location || undefined)
    storageClasses.value = res.data.data ?? []
  } catch {
    storageClasses.value = []
  }
}
watch(() => form.value.location, () => { if (showCreate.value) void loadStorageClasses() })

// The slow reconcile is only a safety net for creates/deletes/size changes and dropped SSE connections.
let es: EventSource | null = null
let reconcileTimer: ReturnType<typeof setInterval> | null = null
let inFlight = false
const RECONCILE_MS = 25000

const engines: { value: DBEngine; label: string; icon: string; default: string }[] = [
  { value: 'postgres', label: 'PostgreSQL', icon: 'mdi-elephant', default: '17-alpine' },
  { value: 'mysql', label: 'MySQL', icon: 'mdi-database', default: '8.4' },
  { value: 'mariadb', label: 'MariaDB', icon: 'mdi-database', default: '11' },
  { value: 'redis', label: 'Redis', icon: 'mdi-database-outline', default: '7-alpine' },
  { value: 'mongodb', label: 'MongoDB', icon: 'mdi-leaf', default: '7.0' },
  { value: 'libsql', label: 'libSQL', icon: 'mdi-database-search', default: 'latest' },
]
const engineDefaults = ref<Record<string, string>>({})
const engineLimits = ref<Record<string, EngineDefault>>({})
const formLimits = computed(() => engineLimits.value[form.value.engine])
const defaultVersion = computed(
  () => engineDefaults.value[form.value.engine] || engines.find((e) => e.value === form.value.engine)?.default || 'latest',
)

// Keeps unchanged row objects so the table patches only what changed instead of flickering.
function mergeList(incoming: DatabaseInstance[]) {
  const byId = new Map(dbs.value.map((d) => [d.id, d]))
  dbs.value = incoming.map((item) => {
    const existing = byId.get(item.id)
    if (existing) { Object.assign(existing, item); return existing }
    return item
  })
}

// Concurrent calls are skipped.
async function reconcile(id: number | null) {
  if (!id || inFlight) return
  inFlight = true
  try {
    mergeList((await databaseApi.list(id)).data.data ?? [])
  } catch {
    // Keep the last good list; SSE or the next reconcile recovers.
  } finally {
    inFlight = false
  }
}

async function loadEngines(id: number) {
  // Rarely change, so fetched once per workspace.
  try {
    const defs = (await databaseApi.engines(id)).data.data ?? []
    engineDefaults.value = Object.fromEntries(defs.map((d) => [d.engine, d.version]))
    engineLimits.value = Object.fromEntries(defs.map((d) => [d.engine, d]))
  } catch {
    // Keep the hardcoded fallbacks.
  }
}

// A status for an unknown instance (created elsewhere) pulls in the new row.
function applyStatus(ev: { id: number; status: DBStatus }) {
  const row = dbs.value.find((d) => d.id === ev.id)
  if (row) row.status = ev.status
  else reconcile(currentWorkspaceId.value)
}

function closeStream() { if (es) { es.close(); es = null } }
function openStream(id: number) {
  closeStream()
  es = new EventSource(databaseApi.workspaceEventsUrl(id))
  es.onmessage = (m) => {
    let msg: { type?: string; data?: { id?: number; status?: DBStatus } }
    try { msg = JSON.parse(m.data) } catch { return } // ignore keep-alives
    if (msg.type === 'status' && msg.data?.id && msg.data.status) {
      applyStatus({ id: msg.data.id, status: msg.data.status })
    }
  }
  // EventSource auto-reconnects on transient network errors; nothing to do here.
}

function stopReconcile() { if (reconcileTimer) { clearInterval(reconcileTimer); reconcileTimer = null } }
function startReconcile() {
  stopReconcile()
  reconcileTimer = setInterval(() => { if (!document.hidden) reconcile(currentWorkspaceId.value) }, RECONCILE_MS)
}

async function loadWorkspace(id: number | null) {
  closeStream(); stopReconcile()
  dbs.value = []
  if (!id) return
  loading.value = true
  loadEngines(id)
  loadSizes(id)
  await reconcile(id)
  loading.value = false
  openStream(id)
  startReconcile()
}

watch(currentWorkspaceId, (id) => loadWorkspace(id), { immediate: true })

// The SSE may have been idle or reconnecting while hidden.
function onVisibility() { if (!document.hidden) reconcile(currentWorkspaceId.value) }
document.addEventListener('visibilitychange', onVisibility)

onBeforeUnmount(() => {
  closeStream(); stopReconcile()
  document.removeEventListener('visibilitychange', onVisibility)
})

function openCreate() {
  form.value = { ...emptyForm(), size: defaultSizeName.value }
  showCreate.value = true
  void loadStorageClasses()
}

async function create() {
  if (!currentWorkspaceId.value) return
  creating.value = true
  try {
    const f = form.value
    await databaseApi.create(currentWorkspaceId.value, f.name.trim(), f.engine, f.version.trim() || undefined, (nodeLocal.value && f.node) || undefined,
      Number(f.size_mb) || undefined, f.location || undefined,
      f.size ? undefined : Number(f.memory_mb) || undefined, f.size ? undefined : Number(f.cpu_cores) || undefined, f.size || undefined,
      f.storage_class || undefined)
    notify.success(t('databases.provisioning'))
    showCreate.value = false
    reconcile(currentWorkspaceId.value) // pull in the new row; SSE then drives it to running
  } catch (e) {
    notify.apiError(e)
  } finally {
    creating.value = false
  }
}

function badge(s: string) {
  return s === 'running' ? 'badge-success' : s === 'failed' ? 'badge-danger' : 'badge-warning'
}
function fmtBytes(n?: number): string {
  if (!n || n <= 0) return '—'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = n, i = 0
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++ }
  return `${v.toFixed(v < 10 && i > 0 ? 1 : 0)} ${units[i]}`
}
</script>

<template>
  <div>
    <div class="page-header">
      <div>
        <h1>{{ $t('nav.data.databases') }}</h1>
        <p class="subtitle">{{ $t('databases.subtitle', { context: ws.contextLabel }) }}</p>
      </div>
      <button v-if="ws.canEdit" class="btn btn-primary" @click="openCreate">
        <span class="mdi mdi-plus"></span> {{ $t('dashboard.quick.newDatabase.label') }}
      </button>
    </div>

    <div class="card">
      <div v-if="loading && dbs.length === 0" class="card-body"><span class="spinner"></span></div>
      <div v-else-if="dbs.length === 0" class="empty-state">
        <span class="mdi mdi-database-outline" style="font-size: 44px; color: var(--text-muted)"></span>
        <h3>{{ $t('databases.empty') }}</h3>
        <p>{{ $t('databases.emptyHint') }}</p>
        <button v-if="ws.canEdit" class="btn btn-primary mt-4" @click="openCreate">{{ $t('databases.provision') }}</button>
      </div>
      <div v-else class="table-wrapper">
        <table>
          <thead><tr>
            <SortHeader :sorter="sorter" column="name" :label="$t('databases.col.database')" />
            <SortHeader :sorter="sorter" column="engine" :label="$t('databases.col.engine')" />
            <SortHeader :sorter="sorter" column="node" :label="$t('dashboard.col.node')" />
            <SortHeader :sorter="sorter" column="size" :label="$t('databases.col.size')" />
            <SortHeader :sorter="sorter" column="status" :label="$t('dashboard.col.status')" />
          </tr></thead>
          <tbody>
            <tr v-for="d in sorter.sorted.value" :key="d.id" class="row-clickable" @click="router.push(`/databases/${d.id}`)">
              <td>
                <div class="cell-id">
                  <PinButton kind="database" :id="d.id" :name="d.display_name || d.name" />
                  <span class="avatar avatar-sm">{{ (d.display_name || d.name).charAt(0).toUpperCase() }}</span>
                  <span class="cell-text">
                    <span class="cell-title">{{ d.display_name || d.name }}
                      <span v-if="d.metadata?.['miabi.io/placement'] === 'dedicated'" class="badge badge-info" style="margin-left: 6px" :title="$t('db.dedicatedTitle')"><span class="mdi mdi-lock-outline"></span> {{ $t('db.dedicated') }}</span>
                    </span>
                    <span class="cell-sub">{{ d.name }}</span>
                  </span>
                </div>
              </td>
              <td class="cell-sub">{{ d.engine }} {{ d.version }}</td>
              <td class="cell-sub">
                <span v-if="d.server_name"><span class="mdi mdi-server-network"></span> {{ d.server_name }}</span>
                <span v-else>—</span>
                <span v-if="isOverlayNetwork(d.network_name)" class="badge badge-neutral" style="margin-left: 6px" :title="$t('runtime.clusterNetworkTitle')">
                  <span class="mdi mdi-lan"></span> {{ $t('runtime.clusterNetwork') }}
                </span>
              </td>
              <td class="cell-sub">{{ fmtBytes(d.size_bytes) }}</td>
              <td><span class="badge badge-dot" :class="badge(d.status)">{{ d.status }}</span></td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <Teleport to="body">
      <AppModal v-if="showCreate" @close="showCreate = false">
        <div class="modal-header">
          <h3>{{ $t('dashboard.quick.newDatabase.label') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="showCreate = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="create">
          <div class="modal-body">
            <div class="form-group">
              <label class="form-label">{{ $t('apps.form.name') }}</label>
              <input v-model="form.name" class="form-input" :placeholder="$t('databases.form.namePlaceholder')" required autofocus />
            </div>
            <LocationPicker v-model="form.location" v-model:node-name="form.node" :allow-pin="nodeLocal" :node-hint="$t('databases.nodeHint')" />
            <div class="form-group">
              <label class="form-label">{{ $t('databases.col.engine') }}</label>
              <div class="engine-grid">
                <button
                  v-for="e in engines"
                  :key="e.value"
                  type="button"
                  class="engine-option"
                  :class="{ active: form.engine === e.value }"
                  @click="form.engine = e.value"
                >
                  <span class="mdi" :class="e.icon"></span>{{ e.label }}
                </button>
              </div>
            </div>
            <div class="form-group">
              <label class="form-label">{{ $t('databases.form.version') }} <span class="text-muted">{{ $t('apps.form.optional') }}</span></label>
              <input v-model="form.version" class="form-input" :placeholder="defaultVersion" />
              <p class="form-hint"><i18n-t keypath="databases.form.versionHint" tag="span"><template #tag><code>{{ form.engine }}:{{ form.version.trim() || defaultVersion }}</code></template></i18n-t></p>
            </div>
            <div v-if="sizeOffer.sizes.length" class="form-group">
              <label class="form-label">{{ $t('databases.col.size') }}</label>
              <select v-model="form.size" class="form-select">
                <option v-if="!sizeOffer.bound" value="">{{ $t('databases.form.custom') }}</option>
                <option v-for="s in sizeOffer.sizes" :key="s.id" :value="s.name">{{ sizeLabel(s) }}{{ s.id === sizeOffer.default_id ? ' ' + $t('apps.form.isDefault') : '' }}</option>
              </select>
              <p class="form-hint">{{ sizeOffer.bound ? $t('databases.form.sizeBoundHint') : $t('databases.form.sizeHint') }}</p>
            </div>
            <div v-if="!form.size" class="form-group">
              <label class="form-label">{{ $t('dashboard.resources.title') }} <span class="text-muted">{{ $t('apps.form.optional') }}</span></label>
              <div class="flex gap-3">
                <input v-model.number="form.memory_mb" type="number" :min="formLimits?.min_memory_mb ?? 0" class="form-input" :placeholder="$t('databases.form.memory')" :aria-label="$t('databases.form.memoryAria')" />
                <input v-model.number="form.cpu_cores" type="number" :min="formLimits?.min_cpu_cores ?? 0" step="0.25" class="form-input" :placeholder="$t('databases.form.cpu')" :aria-label="$t('databases.form.cpu')" />
              </div>
              <p class="form-hint">
                {{ $t('databases.form.resourcesHint') }}
                <template v-if="formLimits">{{ $t('databases.form.engineMinimum', { memory: formLimits.min_memory_mb, cpu: formLimits.min_cpu_cores }) }}</template>
              </p>
            </div>
            <div class="form-group" :style="storageClasses.length > 1 ? undefined : 'margin-bottom: 0'">
              <label class="form-label">{{ $t('databases.form.volumeSize') }} <span class="text-muted">{{ $t('apps.form.optional') }}</span></label>
              <input v-model.number="form.size_mb" type="number" min="0" class="form-input" :placeholder="$t('databases.form.noLimit')" />
              <p class="form-hint">{{ $t('databases.form.volumeHint') }}</p>
            </div>
            <!-- With a single class there is nothing to choose. -->
            <div v-if="storageClasses.length > 1" class="form-group" style="margin-bottom: 0">
              <label class="form-label">{{ $t('databases.form.storage') }}</label>
              <select v-model="form.storage_class" class="form-select">
                <option value="">
                  {{ storageClasses.find(c => c.is_default)?.display_name || $t('wsSettings.securityDefault') }} {{ $t('apps.form.isDefault') }}
                </option>
                <option v-for="c in storageClasses.filter(c => !c.is_default)" :key="c.name" :value="c.name">
                  {{ c.display_name || c.name }}
                </option>
              </select>
              <p class="form-hint">
                {{ storageClasses.find(c => c.name === form.storage_class)?.description
                  || $t('databases.form.storageHint') }}
              </p>
            </div>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showCreate = false">{{ $t('action.cancel') }}</button>
            <button type="submit" class="btn btn-primary" :disabled="creating">{{ creating ? $t('databases.provisioningShort') : $t('db.createDatabase') }}</button>
          </div>
        </form>
      </AppModal>
    </Teleport>
  </div>
</template>

<style scoped>
.engine-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 8px;
}
.engine-option {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 12px 14px;
  border: 1px solid var(--border-input);
  border-radius: var(--radius);
  background: var(--bg-input);
  color: var(--text-secondary);
  font-size: 14px;
  font-family: inherit;
  cursor: pointer;
  transition: all var(--transition);
}
.engine-option .mdi { font-size: 18px; }
.engine-option:hover { border-color: var(--text-muted); }
.engine-option.active {
  border-color: var(--primary-500);
  background: var(--primary-50);
  color: var(--primary-700);
  font-weight: 500;
}
.text-muted { color: var(--text-muted); }
.form-hint code { background: var(--bg-tertiary); padding: 1px 6px; border-radius: 4px; font-family: monospace; }
</style>
