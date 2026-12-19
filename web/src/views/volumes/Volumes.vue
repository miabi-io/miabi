<script setup lang="ts">
import LocationPicker from '@/components/LocationPicker.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { storeToRefs } from 'pinia'
import { useWorkspaceStore } from '@/stores/workspace'
import { useNotificationStore } from '@/stores/notification'
import { volumeApi, usageApi } from '@/api/resources'
import type { Volume, WorkspaceUsage, WorkspaceStorage, StorageClassOption } from '@/api/types'
import { fmtSize } from '@/utils/format'
import { relativeTime } from '@/utils/time'
import AppModal from '@/components/AppModal.vue'
import SortHeader from '@/components/SortHeader.vue'
import PinButton from '@/components/PinButton.vue'
import { useListSort } from '@/composables/useListSort'
import { usePinStore } from '@/stores/pins'
import { timeValue } from '@/utils/listSort'

const ws = useWorkspaceStore()
const { t } = useI18n()
const notify = useNotificationStore()
const router = useRouter()
const { currentWorkspaceId } = storeToRefs(ws)

const volumes = ref<Volume[]>([])
// Client-side filter over the list (matches name, docker name, node, driver, storage class).
const search = ref('')
const filteredVolumes = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return volumes.value
  return volumes.value.filter((v) =>
    [v.display_name, v.name, v.docker_name, v.server_name, v.driver, v.storage_class]
      .some((f) => (f || '').toLowerCase().includes(q)),
  )
})
const pins = usePinStore()
const sorter = useListSort(filteredVolumes, {
  list: 'volumes',
  defaultSort: 'name',
  descFirst: ['size', 'created_at'],
  columns: {
    name: (v) => v.display_name || v.name,
    size: (v) => v.used_bytes ?? v.size_bytes,
    node: (v) => v.server_name,
    storage: (v) => v.storage_class,
    created_at: (v) => timeValue(v.created_at),
  },
  pinned: (v) => pins.isPinned('volume', v.id),
  tiebreak: (v) => v.name,
})
const usage = ref<WorkspaceUsage | null>(null)
const storage = ref<WorkspaceStorage | null>(null)
// Only constrains the UI when enforcement is on; otherwise the server allows any driver.
const sharedAllowed = computed(() => !usage.value || !usage.value.enforced || usage.value.capabilities.shared_storage)
// The workspace must also carry the platform-admin privileged flag, enforced server-side.
const hostAllowed = computed(() => !usage.value || !usage.value.enforced || usage.value.capabilities.privileged_host_mounts)
const loading = ref(false)
const showCreate = ref(false)
const creating = ref(false)
const name = ref('')
const nodeName = ref('')
const volLocation = ref('')
const sizeMb = ref<number | null>(null)
// nfs/cifs are shared rwx for replicated apps; host binds an operator /mnt/* path present on every node.
const driver = ref<'local' | 'nfs' | 'cifs' | 'host'>('local')
const nfsServer = ref('')
const nfsExport = ref('')
const cifsShare = ref('')
const cifsUser = ref('')
const cifsPass = ref('')
const hostPath = ref('')
// Empty means the install registered none and Docker's own directory is the only option.
const storageClasses = ref<StorageClassOption[]>([])
const storageClass = ref('')
// name -> display name, for the Storage column.
const classLabels = ref<Record<string, string>>({})

async function load(id: number | null) {
  if (!id) { volumes.value = []; usage.value = null; storage.value = null; return }
  loading.value = true
  try {
    volumes.value = (await volumeApi.list(id)).data.data ?? []
    void loadStorageClasses()
    usage.value = (await usageApi.get(id)).data.data
    // Non-critical; never block the volume list on it.
    storage.value = (await volumeApi.storage(id).catch(() => null))?.data.data ?? null
  } catch (e) {
    notify.apiError(e)
  } finally {
    loading.value = false
  }
}

// null when unlimited or unmeasured.
const storagePct = computed(() => {
  const s = storage.value
  if (!s || s.limit_mb < 0 || s.limit_mb === 0) return null
  return Math.min(100, Math.round((s.used_bytes / (s.limit_mb * 1024 * 1024)) * 100))
})
watch(currentWorkspaceId, load, { immediate: true })
watch(currentWorkspaceId, (id) => { void pins.load(id) }, { immediate: true })

function openCreate() {
  name.value = ''
  nodeName.value = ''
  volLocation.value = ''
  sizeMb.value = null
  driver.value = 'local'
  nfsServer.value = ''; nfsExport.value = ''
  cifsShare.value = ''; cifsUser.value = ''; cifsPass.value = ''
  hostPath.value = ''
  storageClass.value = ''
  showCreate.value = true
  void loadStorageClasses()
}

// Classes depend on the node, so reload with the location; on failure the create uses the install default.
async function loadStorageClasses() {
  if (!currentWorkspaceId.value) return
  try {
    const res = await volumeApi.storageClasses(currentWorkspaceId.value, volLocation.value || undefined)
    storageClasses.value = res.data.data ?? []
    for (const c of storageClasses.value) classLabels.value[c.name] = c.display_name || c.name
  } catch {
    storageClasses.value = []
  }
}
watch(volLocation, () => { if (showCreate.value) void loadStorageClasses() })

// A shared volume is on every node, so a node only applies to local, node-local classes.
const nodeLocal = computed(() => driver.value === 'local' && !storageClasses.value.find((c) => c.name === storageClass.value)?.shared)

// A class no longer offered (disabled, dropped from the plan) simply shows its name.
function classLabel(name?: string): string {
  if (!name) return '—'
  return classLabels.value[name] || name
}

function driverOpts(): Record<string, string> | undefined {
  if (driver.value === 'nfs') {
    return { o: `addr=${nfsServer.value.trim()},rw`, device: `:${nfsExport.value.trim()}` }
  }
  if (driver.value === 'cifs') {
    const o = [`username=${cifsUser.value.trim()}`, cifsPass.value ? `password=${cifsPass.value}` : '', 'vers=3.0']
      .filter(Boolean)
      .join(',')
    return { o, device: cifsShare.value.trim() }
  }
  if (driver.value === 'host') {
    return { path: hostPath.value.trim() }
  }
  return undefined
}

async function create() {
  if (!currentWorkspaceId.value) return
  creating.value = true
  try {
    const d = driver.value === 'local' ? undefined : driver.value
    await volumeApi.create(currentWorkspaceId.value, name.value.trim(), (nodeLocal.value && nodeName.value) || undefined, sizeMb.value ?? undefined, d, driverOpts(), volLocation.value || undefined, storageClass.value || undefined)
    notify.success(t('notify.volumes.created'))
    showCreate.value = false
    load(currentWorkspaceId.value)
  } catch (e) {
    notify.apiError(e)
  } finally {
    creating.value = false
  }
}

function fmtDate(s?: string) {
  return s ? new Date(s).toLocaleDateString() : '—'
}
</script>

<template>
  <div>
    <div class="page-header">
      <div>
        <h1>{{ $t('volumes.volumes') }}</h1>
        <p class="subtitle">{{ $t('volumes.subtitle', { context: ws.contextLabel }) }}</p>
      </div>
      <button v-if="ws.canEdit" class="btn btn-primary" @click="openCreate">
        <span class="mdi mdi-plus"></span>{{ $t('volumes.newVolume') }}</button>
    </div>

    <div v-if="storage && storage.volume_count > 0" class="card storage-summary">
      <div class="storage-row">
        <div class="storage-figure">
          <span class="storage-used">{{ fmtSize(storage.used_bytes) }}</span>
          <span class="storage-of">{{ $t('volumes.used') }}</span>
          <span class="storage-declared">· {{ $t('volumes.declaredSize', { size: fmtSize(storage.declared_bytes) }) }}<template v-if="storage.limit_mb >= 0"> · {{ $t('volumes.limitSize', { size: fmtSize(storage.limit_mb * 1024 * 1024) }) }}</template></span>
        </div>
        <span v-if="storage.measured_at" class="storage-measured" :title="storage.measured_at">{{ $t('volumes.measured', { when: relativeTime(storage.measured_at) }) }}</span>
        <span v-else class="storage-measured">{{ $t('volumes.notYetMeasured') }}</span>
      </div>
      <div v-if="storagePct !== null" class="storage-bar" :title="$t('volumes.percentOfLimit', { pct: storagePct })">
        <div class="storage-bar-fill" :class="{ 'storage-bar-warn': storagePct >= 80 }" :style="{ width: storagePct + '%' }"></div>
      </div>
    </div>

    <div class="card">
      <div v-if="loading && volumes.length === 0" class="card-body"><span class="spinner"></span></div>
      <div v-else-if="volumes.length === 0" class="empty-state">
        <span class="mdi mdi-harddisk" style="font-size: 44px; color: var(--text-muted)"></span>
        <h3>{{ $t('volumes.noVolumesYet') }}</h3>
        <p>{{ $t('volumes.emptyHint') }}</p>
        <button v-if="ws.canEdit" class="btn btn-primary mt-4" @click="openCreate">{{ $t('volumes.createAVolume') }}</button>
      </div>
      <template v-else>
        <div class="vol-toolbar">
          <div class="vol-count text-muted">
            <strong>{{ filteredVolumes.length }}</strong>
            <template v-if="filteredVolumes.length !== volumes.length"> {{ $t('volumes.ofTotal', { total: volumes.length }) }}</template>
            {{ $t('volumes.volumeNoun', volumes.length) }}
          </div>
          <div class="vol-search">
            <span class="mdi mdi-magnify vol-search-icon"></span>
            <input v-model="search" class="form-input" type="search" :aria-label="$t('volumes.filterVolumes')" :placeholder="$t('volumes.filterPlaceholder')" />
          </div>
        </div>
        <div v-if="filteredVolumes.length === 0" class="empty-state">
          <span class="mdi mdi-magnify" style="font-size: 36px; color: var(--text-muted)"></span>
          <p>{{ $t('volumes.noMatch', { query: search }) }}</p>
          <button class="btn btn-ghost btn-sm mt-4" @click="search = ''">{{ $t('volumes.clearFilter') }}</button>
        </div>
        <div v-else class="table-wrapper">
        <table>
          <thead><tr>
            <SortHeader :sorter="sorter" column="name" :label="$t('volumes.volume')" />
            <SortHeader :sorter="sorter" column="size" :label="$t('volumes.usage')" />
            <SortHeader :sorter="sorter" column="node" :label="$t('volumes.node')" />
            <SortHeader :sorter="sorter" column="storage" :label="$t('volumes.storage')" />
            <SortHeader :sorter="sorter" column="created_at" :label="$t('dashboard.col.created')" />
          </tr></thead>
          <tbody>
            <tr v-for="v in sorter.sorted.value" :key="v.id" class="row-clickable" @click="router.push(`/volumes/${v.id}`)">
              <td>
                <div class="cell-id">
                  <PinButton kind="volume" :id="v.id" :name="v.display_name || v.name" />
                  <span class="avatar avatar-sm"><span class="mdi mdi-harddisk" style="font-size: 14px"></span></span>
                  <span class="cell-text">
                    <span class="cell-title">{{ v.display_name || v.name }}<span
                      v-if="v.access_mode === 'rwx'"
                      class="badge badge-info"
                      style="margin-left: 8px"
                      :title="$t('volumes.rwxHint', { driver: v.driver?.toUpperCase() })"
                    >{{ $t('volumes.sharedDriver', { driver: v.driver }) }}</span><span
                      v-else
                      class="badge badge-muted"
                      style="margin-left: 8px"
                      :title="$t('volumes.rwoHint')"
                    >{{ $t('volumes.local') }}</span></span>
                    <span class="cell-sub">{{ v.docker_name }}</span>
                  </span>
                </div>
              </td>
              <td class="cell-sub">
                <template v-if="v.used_measured_at">
                  <span class="cell-title" style="font-weight: 500">{{ fmtSize(v.used_bytes) }}</span>
                  <span v-if="v.size_bytes"> / {{ fmtSize(v.size_bytes) }}</span>
                </template>
                <template v-else>
                  <span v-if="v.size_bytes">{{ $t('volumes.declaredSize', { size: fmtSize(v.size_bytes) }) }}</span>
                  <span v-else>—</span>
                </template>
              </td>
              <td class="cell-sub">
                <span v-if="v.server_name"><span class="mdi mdi-server-network"></span> {{ v.server_name }}</span>
                <span v-else>—</span>
              </td>
              <td class="cell-sub">{{ classLabel(v.storage_class) }}</td>
              <td class="cell-sub">{{ fmtDate(v.created_at) }}</td>
            </tr>
          </tbody>
        </table>
        </div>
      </template>
    </div>

    <Teleport to="body">
      <AppModal v-if="showCreate" @close="showCreate = false">
        <div class="modal-header">
          <h3>{{ $t('volumes.newVolume') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="showCreate = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="create">
          <div class="modal-body">
            <div class="form-group">
              <label class="form-label">{{ $t('apps.form.name') }}</label>
              <input v-model="name" class="form-input" :placeholder="$t('volumes.namePlaceholder')" required autofocus />
            </div>
            <LocationPicker v-model="volLocation" v-model:node-name="nodeName" :allow-pin="nodeLocal" />
            <div class="form-group">
              <label class="form-label">{{ $t('volumes.type') }}</label>
              <select v-model="driver" class="form-select">
                <option value="local">{{ $t('volumes.localNodeLocal') }}</option>
                <option value="nfs" :disabled="!sharedAllowed">{{ $t('volumes.driverNfs') }}{{ sharedAllowed ? '' : ' — ' + $t('volumes.notInPlan') }}</option>
                <option value="cifs" :disabled="!sharedAllowed">{{ $t('volumes.driverCifs') }}{{ sharedAllowed ? '' : ' — ' + $t('volumes.notInPlan') }}</option>
                <option value="host" :disabled="!hostAllowed">{{ $t('volumes.driverHost') }}{{ hostAllowed ? '' : ' — ' + $t('volumes.privilegedOnly') }}</option>
              </select>
              <p class="form-hint">
                <template v-if="driver === 'local'">{{ $t('volumes.localHint') }}</template>
                <template v-else-if="driver === 'host'">{{ $t('volumes.hostBindHint') }}</template>
                <template v-else>{{ $t('volumes.nasHint') }}</template>
              </p>
              <p v-if="!sharedAllowed" class="form-hint" style="color: var(--warning, #d97706)">
                <span class="mdi mdi-lock-outline"></span>{{ $t('volumes.sharedNotInPlan') }}</p>
            </div>
            <template v-if="driver === 'nfs'">
              <div class="form-row">
                <div class="form-group" style="flex: 1; margin-bottom: 0">
                  <label class="form-label">{{ $t('volumes.nfsServer') }}</label>
                  <input v-model="nfsServer" class="form-input" placeholder="10.0.0.5" required style="font-family: monospace" />
                </div>
                <div class="form-group" style="flex: 1; margin-bottom: 0">
                  <label class="form-label">{{ $t('volumes.exportPath') }}</label>
                  <input v-model="nfsExport" class="form-input" placeholder="/exports/app" required style="font-family: monospace" />
                </div>
              </div>
            </template>
            <template v-else-if="driver === 'cifs'">
              <div class="form-group">
                <label class="form-label">{{ $t('volumes.share') }}</label>
                <input v-model="cifsShare" class="form-input" placeholder="//10.0.0.5/share" required style="font-family: monospace" />
              </div>
              <div class="form-row">
                <div class="form-group" style="flex: 1; margin-bottom: 0">
                  <label class="form-label">{{ $t('volumes.username') }}</label>
                  <input v-model="cifsUser" class="form-input" autocomplete="off" />
                </div>
                <div class="form-group" style="flex: 1; margin-bottom: 0">
                  <label class="form-label">{{ $t('volumes.password') }}</label>
                  <input v-model="cifsPass" type="password" class="form-input" autocomplete="new-password" />
                </div>
              </div>
            </template>
            <template v-else-if="driver === 'host'">
              <div class="form-group">
                <label class="form-label">{{ $t('volumes.hostPath') }}</label>
                <input v-model="hostPath" class="form-input" placeholder="/mnt/nas/app" required style="font-family: monospace" />
                <i18n-t keypath="volumes.hostPathHint" tag="p" class="form-hint"><template #root><code>/mnt/</code></template></i18n-t>
              </div>
            </template>
            <template v-if="driver === 'local' && storageClasses.length > 1">
              <div class="form-group">
                <label class="form-label">{{ $t('volumes.storage') }}</label>
                <select v-model="storageClass" class="form-select">
                  <option value="">
                    {{ storageClasses.find(c => c.is_default)?.display_name || $t('wsSettings.securityDefault') }} {{ $t('apps.form.isDefault') }}
                  </option>
                  <option v-for="c in storageClasses.filter(c => !c.is_default)" :key="c.name" :value="c.name">
                    {{ c.display_name || c.name }}
                  </option>
                </select>
                <p class="form-hint">
                  {{ storageClasses.find(c => c.name === storageClass)?.description
                    || $t('volumes.storageHint') }}
                </p>
              </div>
            </template>
            <div class="form-group" style="margin-bottom: 0; margin-top: 16px">
              <label class="form-label">{{ $t('volumes.sizeLimitMb') }}<span class="text-muted" style="font-weight: 400">{{ $t('volumes.optional') }}</span></label>
              <input v-model.number="sizeMb" type="number" min="0" class="form-input" :placeholder="$t('databases.form.noLimit')" />
              <p class="form-hint">{{ $t('volumes.sizeHint') }}</p>
            </div>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showCreate = false">{{ $t('action.cancel') }}</button>
            <button type="submit" class="btn btn-primary" :disabled="creating">{{ creating ? $t('serviceAccounts.creating') : $t('volumes.createVolume') }}</button>
          </div>
        </form>
      </AppModal>
    </Teleport>
  </div>
</template>

<style scoped>
.subtitle { font-size: 13px; color: var(--text-muted); margin-top: 2px; }

.vol-toolbar {
  display: flex; align-items: center; justify-content: space-between; gap: 12px;
  padding: 12px 20px; border-bottom: 1px solid var(--border-primary); flex-wrap: wrap;
}
.vol-count { font-size: 13px; }
.vol-count strong { color: var(--text-secondary); }
.vol-search { position: relative; }
.vol-search .form-input { width: 260px; max-width: 100%; padding-left: 32px; }
.vol-search-icon {
  position: absolute; left: 10px; top: 50%; transform: translateY(-50%);
  color: var(--text-muted); pointer-events: none; font-size: 16px;
}

.storage-summary { padding: 14px 20px; margin-bottom: 16px; }
.storage-row { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.storage-figure { display: flex; align-items: baseline; gap: 6px; min-width: 0; }
.storage-used { font-size: 18px; font-weight: 600; color: var(--text-primary); }
.storage-of { font-size: 13px; color: var(--text-muted); }
.storage-declared { font-size: 13px; color: var(--text-muted); }
.storage-measured { font-size: 12px; color: var(--text-muted); white-space: nowrap; }
.storage-bar { height: 6px; border-radius: 3px; background: var(--bg-secondary, var(--border-secondary)); margin-top: 10px; overflow: hidden; }
.storage-bar-fill { height: 100%; border-radius: 3px; background: var(--primary-500, #6366f1); transition: width 0.3s ease; }
.storage-bar-fill.storage-bar-warn { background: var(--warning-500, #d97706); }
</style>
