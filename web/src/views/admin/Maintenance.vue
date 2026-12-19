<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  maintenanceApi,
  type MaintenanceLevel,
  type MaintenanceNotice,
  type MaintenancePayload,
  type MaintenancePreflight,
  type MaintenanceState,
  type MaintenanceWindow,
} from '@/api/maintenance'
import { platformBackupApi } from '@/api/platformBackup'
import { useNotificationStore } from '@/stores/notification'
import { useMaintenanceStore } from '@/stores/maintenance'
import { usePagination } from '@/composables/usePagination'
import { useEntitlement } from '@/composables/useEntitlement'
import AnnouncementBannerItem from '@/components/AnnouncementBannerItem.vue'
import AppModal from '@/components/AppModal.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import MaintenanceScreen from '@/components/MaintenanceScreen.vue'
import Pagination from '@/components/Pagination.vue'

const { t } = useI18n()
const notify = useNotificationStore()
const gate = useMaintenanceStore()
const scheduling = useEntitlement('pro_features')
const scheduleLocked = computed(() => !scheduling.mutable.value)
const scheduleNeedsEE = computed(() => scheduling.edition.value === 'community')
const scheduleLockedHint = computed(() => {
  if (scheduleNeedsEE.value) return 'Scheduling maintenance for later needs a paid license (Professional and up). Starting it now does not.'
  if (!scheduling.has.value) return 'Your license does not include maintenance scheduling. Starting maintenance now is not affected.'
  return 'Your license is read-only: scheduled windows still run, but new ones cannot be scheduled.'
})

const state = ref<MaintenanceState | null>(null)
const preflight = ref<MaintenancePreflight | null>(null)
const history = ref<MaintenanceWindow[]>([])
const loading = ref(false)
const checking = ref(false)
const backingUp = ref(false)

const active = computed(() => state.value?.active ?? null)
const pinned = computed(() => state.value?.pinned ?? false)

async function loadState() {
  try {
    state.value = (await maintenanceApi.state()).data.data
  } catch (e) {
    notify.apiError(e)
  }
}

async function loadPreflight() {
  checking.value = true
  try {
    preflight.value = (await maintenanceApi.preflight()).data.data
  } catch (e) {
    notify.apiError(e)
  } finally {
    checking.value = false
  }
}

const { pageable, goToPage } = usePagination(async (page) => {
  try {
    const res = await maintenanceApi.history(page, 10)
    history.value = res.data.data
    pageable.value = res.data.pageable
  } catch (e) {
    notify.apiError(e)
  }
})

async function reload() {
  loading.value = true
  await Promise.all([loadState(), loadPreflight()])
  loading.value = false
  void gate.refresh()
}

onMounted(reload)

const levels: { value: MaintenanceLevel; label: string; hint: string }[] = [
  { value: 'read_only', label: 'Read-only', hint: 'Users can sign in and look around; every change is refused.' },
  { value: 'full', label: 'Full', hint: 'Users see a maintenance screen; only platform admins can use the console and API.' },
]
const notices = [
  { value: 0, label: 'No advance notice' },
  { value: 15, label: '15 minutes before' },
  { value: 60, label: '1 hour before' },
  { value: 24 * 60, label: '1 day before' },
  { value: 3 * 24 * 60, label: '3 days before' },
]

interface Form {
  level: MaintenanceLevel
  message: string
  reason: string
  when: 'now' | 'later'
  starts_at: string
  ends_at: string
  pause_work: boolean
  notice_minutes: number
  allow_ips: string
}

const blank = (): Form => ({
  level: 'full', message: '', reason: '', when: 'now', starts_at: '', ends_at: '',
  pause_work: true, notice_minutes: 60, allow_ips: '',
})
const form = ref<Form>(blank())
const editing = ref<MaintenanceWindow | null>(null)
const showModal = ref(false)
const saving = ref(false)
const editingActive = computed(() => editing.value?.status === 'active')

function openStart(when: 'now' | 'later') {
  editing.value = null
  form.value = { ...blank(), when }
  showModal.value = true
}

function openEdit(w: MaintenanceWindow) {
  editing.value = w
  form.value = {
    level: w.level,
    message: w.message,
    reason: w.reason,
    when: w.status === 'upcoming' ? 'later' : 'now',
    starts_at: toLocalInput(w.starts_at),
    ends_at: toLocalInput(w.ends_at),
    pause_work: w.pause_work,
    notice_minutes: w.notice_minutes,
    allow_ips: (w.allow_ips ?? []).join('\n'),
  }
  showModal.value = true
}

function extendBy(minutes: number) {
  const base = form.value.ends_at
    ? new Date(form.value.ends_at)
    : form.value.when === 'later' && form.value.starts_at ? new Date(form.value.starts_at) : new Date()
  form.value.ends_at = toLocalInput(new Date(base.getTime() + minutes * 60_000).toISOString())
}

const preview = computed<MaintenanceNotice>(() => ({
  level: form.value.level,
  status: 'active',
  message: form.value.message.trim(),
  starts_at: toISO(form.value.starts_at) || new Date().toISOString(),
  ends_at: toISO(form.value.ends_at) || null,
}))

async function save() {
  const f = form.value
  const payload: MaintenancePayload = {
    level: f.level,
    message: f.message.trim(),
    reason: f.reason.trim(),
    ends_at: toISO(f.ends_at) || undefined,
    pause_work: f.pause_work,
    allow_ips: f.allow_ips.split(/[\s,]+/).map((s) => s.trim()).filter(Boolean),
  }
  if (f.when === 'later') {
    if (!f.starts_at) {
      notify.error('Pick when the maintenance starts')
      return
    }
    payload.starts_at = toISO(f.starts_at)
    payload.notice_minutes = f.notice_minutes
  }
  saving.value = true
  try {
    if (editing.value) {
      await maintenanceApi.update(editing.value.id, payload)
      notify.success('Maintenance window saved')
    } else {
      const res = await maintenanceApi.start(payload)
      notify.success(res.data.data.status === 'active' ? 'Maintenance started' : 'Maintenance scheduled')
    }
    showModal.value = false
    await reload()
  } catch (e) {
    notify.apiError(e)
  } finally {
    saving.value = false
  }
}

const ending = ref<MaintenanceWindow | null>(null)
const endBusy = ref(false)
async function endWindow() {
  const w = ending.value
  if (!w) return
  endBusy.value = true
  try {
    await maintenanceApi.end(w.id)
    notify.success(w.status === 'active' ? 'Maintenance ended' : 'Scheduled maintenance cancelled')
    ending.value = null
    await reload()
    await goToPage(0)
  } catch (e) {
    notify.apiError(e)
  } finally {
    endBusy.value = false
  }
}

async function backUpNow() {
  backingUp.value = true
  try {
    await platformBackupApi.create({ database: true, volumes: [] })
    notify.success('Platform backup started; it shows on the Platform Backup page')
  } catch (e) {
    notify.apiError(e)
  } finally {
    backingUp.value = false
  }
}

const inFlight = computed(() => {
  const p = preflight.value
  if (!p) return []
  return [
    { label: 'Deployments', value: p.deployments_in_flight },
    { label: 'Pipeline runs', value: p.pipeline_runs_in_flight },
    { label: 'Database backups', value: p.backups_in_flight },
    { label: 'Platform backups', value: p.platform_backups_in_flight },
    { label: 'Workspace exports & migrations', value: p.workspace_bundles_in_flight },
    { label: 'Location migrations', value: p.location_migrations_in_flight },
  ]
})
const busyCount = computed(() => inFlight.value.reduce((n, i) => n + i.value, 0))

function levelLabel(l: MaintenanceLevel) {
  return l === 'full' ? 'Full' : 'Read-only'
}
function sourceLabel(w: MaintenanceWindow) {
  switch (w.source) {
    case 'cli': return 'CLI'
    case 'upgrade': return 'miabi upgrade'
    case 'env': return 'MIABI_MAINTENANCE_MODE'
    case 'setting': return 'Former maintenance setting'
    default: return w.created_by_name || 'Console'
  }
}
function duration(w: MaintenanceWindow) {
  const end = w.ended_at ? new Date(w.ended_at).getTime() : Date.now()
  const mins = Math.max(0, Math.round((end - new Date(w.starts_at).getTime()) / 60_000))
  return mins < 60 ? `${mins} min` : `${Math.floor(mins / 60)} h ${mins % 60} min`
}
function age(iso: string | null) {
  if (!iso) return 'never'
  const h = Math.round((Date.now() - new Date(iso).getTime()) / 3_600_000)
  return h < 1 ? 'less than an hour ago' : h < 48 ? `${h} h ago` : `${Math.round(h / 24)} days ago`
}

// The datetime-local input speaks local wall-clock time; the API speaks RFC3339.
function toISO(v?: string) {
  return v ? new Date(v).toISOString() : ''
}
function toLocalInput(iso?: string | null) {
  if (!iso) return ''
  const d = new Date(iso)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}
function fmt(iso?: string | null) {
  return iso ? new Date(iso).toLocaleString() : '—'
}
</script>

<template>
  <div>
    <div class="page-header">
      <div>
        <h1>Maintenance</h1>
        <p class="text-muted">
          Take the platform out of service for upgrades, restores and infrastructure work. Running
          applications keep serving traffic; what changes is who can use the console and the API.
        </p>
      </div>
      <div v-if="state && !pinned" class="header-actions">
        <button class="btn btn-secondary" :disabled="scheduleLocked" :title="scheduleLocked ? scheduleLockedHint : ''" @click="openStart('later')">
          <span class="mdi" :class="scheduleLocked ? 'mdi-lock-outline' : 'mdi-calendar-clock'"></span> Schedule
          <span v-if="scheduleNeedsEE" class="badge badge-neutral">Enterprise</span>
        </button>
        <button v-if="!active" class="btn btn-primary" @click="openStart('now')">
          <span class="mdi mdi-wrench-clock"></span> Start maintenance
        </button>
      </div>
    </div>

    <div v-if="loading && !state" class="card"><div class="card-body"><span class="spinner"></span></div></div>

    <template v-else-if="state">
      <div v-if="pinned" class="card pinned">
        <div class="card-body">
          <span class="mdi mdi-lock-outline"></span>
          <div>
            <strong>Pinned by the environment.</strong>
            <code>MIABI_MAINTENANCE_MODE={{ active?.level }}</code> holds the platform in maintenance. Remove
            the variable and restart Miabi to open it again; this page cannot change it.
          </div>
        </div>
      </div>

      <div class="card">
        <div class="card-body">
          <div class="status-head">
            <h2 class="card-title">Status</h2>
            <span v-if="active" class="badge" :class="active.level === 'full' ? 'badge-danger' : 'badge-warning'">
              {{ levelLabel(active.level) }} maintenance
            </span>
            <span v-else class="badge badge-success">Open</span>
          </div>

          <template v-if="active">
            <dl class="facts">
              <dt>Since</dt><dd>{{ fmt(active.starts_at) }} <span class="text-muted">({{ duration(active) }})</span></dd>
              <dt>Expected end</dt><dd>{{ active.ends_at ? fmt(active.ends_at) : 'Open-ended — ends when you end it' }}</dd>
              <dt>Started by</dt><dd>{{ sourceLabel(active) }}</dd>
              <dt>Work</dt>
              <dd>
                <span v-if="active.pause_work" class="badge badge-warning">Paused</span>
                <span v-else class="badge badge-neutral">Running</span>
                <span class="text-muted text-sm">
                  {{ active.pause_work ? 'Deploys, pipelines, backups and scheduled jobs wait until it ends.' : 'Queued deploys and scheduled jobs keep running.' }}
                </span>
              </dd>
              <template v-if="active.allow_ips?.length">
                <dt>Also allowed</dt><dd class="mono">{{ active.allow_ips.join(', ') }}</dd>
              </template>
              <template v-if="active.reason">
                <dt>Reason</dt><dd>{{ active.reason }}</dd>
              </template>
            </dl>
            <div v-if="!pinned" class="status-actions">
              <button class="btn btn-secondary btn-sm" @click="openEdit(active)">
                <span class="mdi mdi-pencil-outline"></span> Edit or extend
              </button>
              <button class="btn btn-danger btn-sm" @click="ending = active">
                <span class="mdi mdi-stop-circle-outline"></span> End maintenance
              </button>
            </div>
          </template>
          <p v-else class="text-muted">
            The platform is open. Platform admins always keep access during maintenance; signed-in users
            see a maintenance screen (full) or lose the ability to change anything (read-only).
          </p>
        </div>
      </div>

      <div class="card">
        <div class="card-body">
          <div class="status-head">
            <h2 class="card-title">Pre-flight</h2>
            <button class="btn btn-ghost btn-sm" :disabled="checking" @click="loadPreflight">
              <span class="mdi" :class="checking ? 'mdi-loading mdi-spin' : 'mdi-refresh'"></span> Check again
            </button>
          </div>
          <template v-if="preflight">
            <p class="text-muted text-sm">
              {{ busyCount ? `${busyCount} operation${busyCount === 1 ? '' : 's'} still running. Starting maintenance does not stop them; with work paused, nothing new starts.` : 'Nothing is running right now.' }}
            </p>
            <div class="stat-grid">
              <div v-for="i in inFlight" :key="i.label" class="stat" :class="{ busy: i.value > 0 }">
                <div class="stat-value">{{ i.value }}</div>
                <div class="stat-label">{{ i.label }}</div>
              </div>
              <div class="stat">
                <div class="stat-value">{{ preflight.nodes_online }}/{{ preflight.nodes_total }}</div>
                <div class="stat-label">Remote nodes online</div>
              </div>
              <div class="stat">
                <div class="stat-value">{{ preflight.runners_online }}/{{ preflight.runners_total }}</div>
                <div class="stat-label">Runners online</div>
              </div>
            </div>

            <div class="backup-row" :class="{ warn: preflight.platform_backup_stale }">
              <span class="mdi" :class="preflight.platform_backup_stale ? 'mdi-alert-outline' : 'mdi-check-circle-outline'"></span>
              <span>Last platform backup: <strong>{{ age(preflight.last_platform_backup_at) }}</strong></span>
              <button class="btn btn-secondary btn-sm" :disabled="backingUp" @click="backUpNow">
                {{ backingUp ? 'Starting…' : 'Back up now' }}
              </button>
              <router-link to="/admin/platform-backup" class="text-sm">Platform Backup</router-link>
            </div>

            <div v-if="preflight.queues?.length" class="table-wrapper">
              <table>
                <thead>
                  <tr><th>Queue</th><th>Pending</th><th>Active</th><th>State</th><th>During paused work</th></tr>
                </thead>
                <tbody>
                  <tr v-for="q in preflight.queues" :key="q.name">
                    <td class="mono">{{ q.name }}</td>
                    <td>{{ q.pending }}</td>
                    <td>{{ q.active }}</td>
                    <td><span class="badge" :class="q.paused ? 'badge-warning' : 'badge-success'">{{ q.paused ? 'paused' : 'running' }}</span></td>
                    <td class="text-muted text-sm">{{ q.held ? 'Held' : 'Keeps running (notifications, exports)' }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
            <p v-else-if="preflight.queues_unavailable" class="text-muted text-sm">Queue statistics are unavailable (Redis did not answer).</p>
          </template>
        </div>
      </div>

      <div v-if="state.upcoming.length" class="card">
        <div class="card-body">
          <h2 class="card-title">Scheduled</h2>
          <p v-if="scheduleLocked" class="text-muted text-sm">These windows still start and end on time. You can cancel them, but not edit them.</p>
          <div class="table-wrapper">
            <table>
              <thead>
                <tr><th>Level</th><th>Starts</th><th>Ends</th><th>Notice</th><th>Message</th><th></th></tr>
              </thead>
              <tbody>
                <tr v-for="w in state.upcoming" :key="w.id">
                  <td><span class="badge" :class="w.level === 'full' ? 'badge-danger' : 'badge-warning'">{{ levelLabel(w.level) }}</span></td>
                  <td>{{ fmt(w.starts_at) }}</td>
                  <td>{{ fmt(w.ends_at) }}</td>
                  <td>{{ notices.find((n) => n.value === w.notice_minutes)?.label ?? `${w.notice_minutes} min before` }}</td>
                  <td class="cell-sub">{{ w.message || '—' }}</td>
                  <td class="right">
                    <button class="btn btn-ghost btn-sm" :disabled="pinned || scheduleLocked" :title="scheduleLocked ? scheduleLockedHint : ''" @click="openEdit(w)">Edit</button>
                    <button class="btn btn-ghost btn-sm" :disabled="pinned" @click="ending = w">Cancel</button>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>

      <div class="card">
        <div class="card-body">
          <h2 class="card-title">History</h2>
          <p v-if="!history.length" class="text-muted">No maintenance has ended yet.</p>
          <div v-else class="table-wrapper">
            <table>
              <thead>
                <tr><th>Level</th><th>Started</th><th>Duration</th><th>Started by</th><th>Ended by</th><th>Message</th></tr>
              </thead>
              <tbody>
                <tr v-for="w in history" :key="w.id">
                  <td>
                    <span class="badge badge-neutral">{{ levelLabel(w.level) }}</span>
                    <span v-if="w.cancelled" class="badge badge-neutral">cancelled</span>
                  </td>
                  <td>{{ fmt(w.starts_at) }}</td>
                  <td>{{ w.cancelled ? '—' : duration(w) }}</td>
                  <td>{{ sourceLabel(w) }}</td>
                  <td>{{ w.ended_by_name || (w.ends_at && w.ended_at === w.ends_at ? 'Scheduled end' : '—') }}</td>
                  <td class="cell-sub">{{ w.message || '—' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <Pagination :pageable="pageable" @page="goToPage" />
        </div>
      </div>
    </template>

    <Teleport to="body">
      <AppModal v-if="showModal" max-width="760px" @close="showModal = false">
        <div class="modal-header">
          <h3>{{ editing ? 'Edit maintenance' : form.when === 'now' ? 'Start maintenance' : 'Schedule maintenance' }}</h3>
          <button class="btn-icon btn-icon-muted" aria-label="Close" @click="showModal = false">
            <span class="mdi mdi-close"></span>
          </button>
        </div>
        <form @submit.prevent="save">
          <div class="modal-body">
            <div class="form-group">
              <label class="form-label">Level</label>
              <div class="level-grid">
                <label v-for="l in levels" :key="l.value" class="level-option" :class="{ selected: form.level === l.value }">
                  <input v-model="form.level" type="radio" name="level" :value="l.value" />
                  <span>
                    <strong>{{ l.label }}</strong>
                    <span class="form-hint">{{ l.hint }}</span>
                  </span>
                </label>
              </div>
            </div>

            <div class="form-group">
              <label class="form-label">Message for users</label>
              <textarea v-model="form.message" class="form-input" rows="3" maxlength="500"
                placeholder="We are upgrading the platform. Your applications keep running."></textarea>
              <span class="form-hint">{{ form.message.length }}/500 — leave empty for a standard, translated message.</span>
            </div>

            <div class="form-group">
              <label class="form-label">Internal reason</label>
              <input v-model="form.reason" class="form-input" maxlength="1000" placeholder="Upgrade to 1.11 and PostgreSQL minor update" />
              <span class="form-hint">Admins only: the history and the audit log keep it.</span>
            </div>

            <div v-if="!editingActive" class="form-group">
              <label class="form-label">Starts</label>
              <div class="inline-radios">
                <label class="check-row"><input v-model="form.when" type="radio" value="now" /> Now</label>
                <label class="check-row" :title="scheduleLocked ? scheduleLockedHint : ''">
                  <input v-model="form.when" type="radio" value="later" :disabled="scheduleLocked" /> At a set time
                  <span v-if="scheduleNeedsEE" class="badge badge-neutral"><span class="mdi mdi-lock-outline"></span>Enterprise</span>
                </label>
              </div>
            </div>

            <div class="form-row">
              <div v-if="form.when === 'later' && !editingActive" class="form-group">
                <label class="form-label">Start time</label>
                <input v-model="form.starts_at" class="form-input" type="datetime-local" required />
              </div>
              <div class="form-group">
                <label class="form-label">Expected end</label>
                <input v-model="form.ends_at" class="form-input" type="datetime-local" />
                <div class="quick">
                  <button type="button" class="btn btn-ghost btn-sm" @click="extendBy(30)">+30 min</button>
                  <button type="button" class="btn btn-ghost btn-sm" @click="extendBy(60)">+1 h</button>
                  <button type="button" class="btn btn-ghost btn-sm" @click="extendBy(120)">+2 h</button>
                  <button v-if="form.ends_at" type="button" class="btn btn-ghost btn-sm" @click="form.ends_at = ''">Clear</button>
                </div>
                <span class="form-hint">Maintenance ends by itself at this time. Leave empty to end it yourself.</span>
              </div>
            </div>

            <div v-if="form.when === 'later' && !editingActive" class="form-group">
              <label class="form-label">Advance notice</label>
              <select v-model.number="form.notice_minutes" class="form-select">
                <option v-for="n in notices" :key="n.value" :value="n.value">{{ n.label }}</option>
              </select>
              <span class="form-hint">
                Users see a banner from this point. With an Enterprise licence a pinned announcement goes out too.
              </span>
            </div>

            <div class="form-group">
              <label class="check-row">
                <input v-model="form.pause_work" type="checkbox" />
                Pause deploys, pipelines, backups and scheduled jobs
              </label>
              <span class="form-hint">
                They wait and run when maintenance ends, and Git pushes to GitOps sources sync then. Notifications
                and exports keep going. Needed before a platform restore.
              </span>
            </div>

            <div class="form-group">
              <label class="form-label">Also allow these addresses</label>
              <textarea v-model="form.allow_ips" class="form-input mono" rows="2" placeholder="203.0.113.10&#10;10.0.0.0/8"></textarea>
              <span class="form-hint">IP addresses or CIDR ranges that keep full access, e.g. a status checker or a team VPN.</span>
            </div>

            <span class="form-label">What users see</span>
            <MaintenanceScreen v-if="form.level === 'full'" :preview="preview" />
            <div v-else class="preview-frame">
              <AnnouncementBannerItem severity="warning" :title="t('maintenance.banner.readOnlyTitle')"
                :body="preview.message || t('maintenance.banner.readOnlyBody')" />
            </div>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showModal = false">Cancel</button>
            <button type="submit" class="btn btn-primary" :disabled="saving">
              {{ saving ? 'Saving…' : editing ? 'Save' : form.when === 'now' ? 'Start now' : 'Schedule' }}
            </button>
          </div>
        </form>
      </AppModal>
    </Teleport>

    <ConfirmDialog
      :open="!!ending"
      :title="ending?.status === 'active' ? 'End maintenance?' : 'Cancel scheduled maintenance?'"
      :message="ending?.status === 'active'
        ? 'Users get the platform back right away, and paused work resumes.'
        : 'The window is removed and any advance notice is withdrawn.'"
      :confirm-label="ending?.status === 'active' ? 'End maintenance' : 'Cancel it'"
      variant="danger"
      :busy="endBusy"
      @confirm="endWindow"
      @cancel="ending = null"
    />
  </div>
</template>

<style scoped>
.badge {
  white-space: nowrap;
}

.header-actions {
  display: flex;
  gap: 8px;
}

.pinned .card-body {
  display: flex;
  gap: 12px;
  align-items: flex-start;
}

.pinned .mdi {
  font-size: 22px;
  color: var(--text-muted);
}

.status-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}

.status-head .card-title {
  margin: 0;
}

.facts {
  display: grid;
  grid-template-columns: max-content 1fr;
  gap: 8px 20px;
  margin: 0;
}

.facts dt {
  color: var(--text-muted);
}

.facts dd {
  margin: 0;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.status-actions {
  display: flex;
  gap: 8px;
  margin-top: 16px;
}

.stat-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
  gap: 10px;
  margin: 12px 0;
}

.stat {
  padding: 10px 12px;
  border: 1px solid var(--border-secondary);
  border-radius: 8px;
}

.stat.busy {
  border-color: var(--warning, #d97706);
}

.stat-value {
  font-size: 20px;
  font-weight: 600;
}

.stat-label {
  font-size: 12px;
  color: var(--text-muted);
}

.backup-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  margin: 4px 0 16px;
}

.backup-row.warn .mdi {
  color: var(--warning, #d97706);
}

.backup-row .mdi-check-circle-outline {
  color: var(--success, #16a34a);
}

.cell-sub {
  max-width: 320px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--text-tertiary);
}

.right {
  text-align: right;
  white-space: nowrap;
}

.form-row {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: 16px;
}

.level-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}

.level-option {
  display: flex;
  gap: 10px;
  align-items: flex-start;
  padding: 10px 12px;
  border: 1px solid var(--border-secondary);
  border-radius: 8px;
  cursor: pointer;
}

.level-option.selected {
  border-color: var(--accent, #2563eb);
}

.level-option input {
  width: auto;
  margin-top: 3px;
}

.level-option .form-hint {
  display: block;
}

.inline-radios {
  display: flex;
  gap: 20px;
}

.check-row {
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--text-primary);
}

.check-row input {
  width: auto;
  margin: 0;
}

.quick {
  display: flex;
  gap: 4px;
  margin-top: 6px;
}

.preview-frame {
  padding: 12px;
  border: 1px dashed var(--border-secondary);
  border-radius: 8px;
}
</style>
