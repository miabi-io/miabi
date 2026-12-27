<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import { storeToRefs } from 'pinia'
import { useRoute, useRouter } from 'vue-router'
import { useWorkspaceStore } from '@/stores/workspace'
import { useImageRef } from '@/composables/useImageRef'
import { useNotificationStore } from '@/stores/notification'
import { jobApi, usageApi, type CronJobInput } from '@/api/resources'
import { appApi } from '@/api/apps'
import { registryApi } from '@/api/registries'
import type { Job, CronJob, JobDefinition, JobEnvVar, Application, Registry } from '@/api/types'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import AppModal from '@/components/AppModal.vue'
import JobEnvEditor from '@/components/JobEnvEditor.vue'
import SortHeader from '@/components/SortHeader.vue'
import { useListSort } from '@/composables/useListSort'
import { statusRank, timeValue } from '@/utils/listSort'

const ws = useWorkspaceStore()
const imageRef = useImageRef()
const { t } = useI18n()
const notify = useNotificationStore()
const { currentWorkspaceId } = storeToRefs(ws)

type JobsTab = 'runs' | 'scheduled' | 'declared'
const route = useRoute()
const router = useRouter()
const TABS: JobsTab[] = ['runs', 'scheduled', 'declared']
const tab = ref<JobsTab>(TABS.includes(route.query.tab as JobsTab) ? (route.query.tab as JobsTab) : 'runs')

const SOURCES = ['manual', 'api', 'scheduled', 'beforeRelease', 'release', 'gitops', 'apply'] as const
const STATUSES = ['pending', 'running', 'succeeded', 'failed', 'canceled', 'skipped'] as const
const qs = (k: string) => (typeof route.query[k] === 'string' ? (route.query[k] as string) : '')
// ?app= takes an id or a name, resolved once the apps load, so links can use either.
const appQuery = ref(qs('app'))
const filter = ref({ app: 0, status: qs('status'), source: qs('source'), q: qs('q') })
const filtered = computed(() => !!(filter.value.app || filter.value.status || filter.value.source || filter.value.q))
function clearFilters() { filter.value = { app: 0, status: '', source: '', q: '' } }
function matchesText(...parts: (string | undefined)[]) {
  const q = filter.value.q.trim().toLowerCase()
  return !q || parts.some((p) => (p || '').toLowerCase().includes(q))
}
function matchesApp(appId: number) { return !filter.value.app || appId === filter.value.app }
const shownJobs = computed(() => jobs.value.filter((j) => matchesText(j.name, cmd(j.command), j.app_name)))
const runSorter = useListSort(shownJobs, {
  list: 'jobs',
  defaultSort: 'started_at',
  defaultDesc: true,
  descFirst: ['started_at'],
  columns: {
    app: (j) => j.app_name || j.name,
    source: (j) => j.source,
    status: (j) => statusRank(j.status),
    exit: (j) => j.exit_code,
    started_at: (j) => timeValue(j.started_at || j.created_at),
  },
  tiebreak: (j) => String(j.id).padStart(12, '0'),
})
const shownCron = computed(() => cronJobs.value.filter((c) => matchesApp(c.application_id) && matchesText(c.name, c.display_name, cmd(c.command), c.app_name)))
const shownDefs = computed(() => definitions.value.filter((d) => matchesApp(d.application_id) && matchesText(d.name, cmd(d.command), d.app_name)))
function resolveAppQuery() {
  const v = appQuery.value.replace(/^#/, '').trim()
  if (!v) return
  const byId = Number(v)
  const hit = apps.value.find((a) => (byId && a.id === byId) || a.name === v)
  appQuery.value = ''
  if (hit && filter.value.app !== hit.id) filter.value.app = hit.id
}
watch([tab, filter], () => {
  const f = filter.value
  const query: Record<string, string> = {}
  if (tab.value !== 'runs') query.tab = tab.value
  if (f.app) query.app = String(f.app)
  if (f.status) query.status = f.status
  if (f.source) query.source = f.source
  if (f.q) query.q = f.q
  router.replace({ query })
}, { deep: true })
const jobs = ref<Job[]>([])
const cronJobs = ref<CronJob[]>([])
const definitions = ref<JobDefinition[]>([])
function managedBy(m?: Record<string, string>) { return m?.['miabi.io/managed-by'] || '' }
// GitOps owns these: the console may run them, pause and resume a schedule, nothing else.
function gitopsOwned(m?: Record<string, string>) { return managedBy(m) === 'gitops' }
const apps = ref<Application[]>([])
const registries = ref<Registry[]>([])
let poll: ReturnType<typeof setInterval> | null = null

const hasActive = computed(() => jobs.value.some((j) => j.status === 'pending' || j.status === 'running'))

// Mirrors the server rule so the run-as field explains itself instead of a 400.
const requireNonRoot = ref(false)
function runAsUserError(v: string): string {
  v = v.trim()
  if (!v) return ''
  if (!/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,31})?$/.test(v)) {
    return t('appDetail.settings.runAsUserFormat')
  }
  if (requireNonRoot.value && !/^[1-9][0-9]*(:[0-9]+)?$/.test(v)) {
    return t('jobs.runAsUserNonRoot')
  }
  return ''
}
const runUserError = computed(() => runAsUserError(runForm.value.run_as_user))
const cronUserError = computed(() => runAsUserError(cronForm.value.run_as_user))

let linkedJob = Number(useRoute().query.job) || 0

async function load() {
  const id = currentWorkspaceId.value
  if (!id) { jobs.value = []; cronJobs.value = []; definitions.value = []; return }
  try {
    const [j, c, d, a, r] = await Promise.all([
      jobApi.list(id, { appId: filter.value.app, status: filter.value.status, source: filter.value.source }),
      jobApi.cronJobs(id),
      jobApi.definitions(id),
      appApi.list(id),
      registryApi.list(id),
    ])
    jobs.value = j.data.data ?? []
    cronJobs.value = c.data.data ?? []
    definitions.value = d.data.data ?? []
    apps.value = a.data.data ?? []
    registries.value = r.data.data ?? []
    if (appQuery.value) resolveAppQuery()
    // Separate + best-effort: a usage error must not blank the jobs list.
    try { requireNonRoot.value = (await usageApi.get(id)).data.data?.capabilities?.require_non_root === true } catch { requireNonRoot.value = false }
    if (logModal.value) {
      const fresh = jobs.value.find((x) => x.id === logModal.value?.id)
      if (fresh) logModal.value = fresh
    } else if (linkedJob) {
      // A deployment's pre-release step links here; the run may be older than the list's window.
      const jobId = linkedJob
      linkedJob = 0
      logModal.value = jobs.value.find((x) => x.id === jobId) ?? (await jobApi.get(id, jobId)).data.data
    }
  } catch (e) { notify.apiError(e) }
}

watch(currentWorkspaceId, load, { immediate: true })
watch(() => [filter.value.app, filter.value.status, filter.value.source], load)
poll = setInterval(() => { if (hasActive.value || logModal.value) load() }, 4000)
onBeforeUnmount(() => { if (poll) clearInterval(poll) })

function splitCommand(s: string): string[] {
  return s.trim().split(/\s+/).filter(Boolean)
}
function appName(id: number) {
  return apps.value.find((a) => a.id === id)?.name || t('db.appNumber', { id })
}

// --- Run a one-off job ---
const showRun = ref(false)
const running = ref(false)
const runForm = ref<{ app: number | null; name: string; command: string; image: string; registry: number | null; run_as_user: string; timeout: number; env: JobEnvVar[]; inherit_env: boolean }>({ app: null, name: '', command: '', image: '', registry: null, run_as_user: '', timeout: 0, env: [], inherit_env: true })
function openRun() {
  runForm.value = { app: apps.value[0]?.id ?? null, name: '', command: '', image: '', registry: null, run_as_user: '', timeout: 0, env: [], inherit_env: true }
  showRun.value = true
}
async function run() {
  const id = currentWorkspaceId.value
  if (!id) return
  if (!runForm.value.app) { notify.error(t('notify.jobs.selectAnApplication')); return }
  const command = splitCommand(runForm.value.command)
  if (command.length === 0) { notify.error(t('notify.jobs.aCommandIsRequired')); return }
  running.value = true
  try {
    const image = runForm.value.image.trim()
    await jobApi.run(id, {
      application_id: runForm.value.app,
      name: runForm.value.name.trim() || undefined,
      command,
      image: image || undefined,
      registry_id: image ? runForm.value.registry : undefined,
      run_as_user: runForm.value.run_as_user.trim() || undefined,
      timeout_secs: runForm.value.timeout > 0 ? runForm.value.timeout : undefined,
      env: envRows(runForm.value.env),
      inherit_env: runForm.value.inherit_env,
    })
    notify.success(t('notify.jobs.jobStarted'))
    showRun.value = false
    tab.value = 'runs'
    load()
  } catch (e) { notify.apiError(e) }
  finally { running.value = false }
}

// Blank rows are the editor's spare lines, not variables.
function envRows(env: JobEnvVar[]): JobEnvVar[] {
  return env.filter((v) => v.key.trim() !== '').map((v) => ({ ...v, key: v.key.trim() }))
}

const logModal = ref<Job | null>(null)
function viewLogs(j: Job) { logModal.value = j }
async function cancelJob(j: Job) {
  const id = currentWorkspaceId.value
  if (!id) return
  try { await jobApi.cancel(id, j.id); notify.success(t('notify.jobs.jobCanceled')); load() }
  catch (e) { notify.apiError(e) }
}
async function deleteJob(j: Job) {
  const id = currentWorkspaceId.value
  if (!id) return
  try { await jobApi.remove(id, j.id); load() }
  catch (e) { notify.apiError(e) }
}

// --- CronJobs ---
const showCron = ref(false)
const savingCron = ref(false)
const editingCronId = ref<number | null>(null)
const cronManaged = ref('')
const cronLocked = computed(() => cronManaged.value === 'gitops')
const editingCron = ref<CronJob | null>(null)
const cronForm = ref<{ app: number | null; name: string; display_name: string; schedule: string; image: string; registry: number | null; run_as_user: string; concurrency_policy: 'allow' | 'forbid' | 'replace'; enabled: boolean; timeout_secs: number; history_limit: number; env: JobEnvVar[]; inherit_env: boolean }>(
  { app: null, name: '', display_name: '', schedule: '0 3 * * *', image: '', registry: null, run_as_user: '', concurrency_policy: 'allow', enabled: true, timeout_secs: 0, history_limit: 0, env: [], inherit_env: true },
)
const cronCommandStr = ref('')

function openCreateCron() {
  editingCronId.value = null
  editingCron.value = null
  cronManaged.value = ''
  cronForm.value = { app: apps.value[0]?.id ?? null, name: '', display_name: '', schedule: '0 3 * * *', image: '', registry: null, run_as_user: '', concurrency_policy: 'allow', enabled: true, timeout_secs: 0, history_limit: 0, env: [], inherit_env: true }
  cronCommandStr.value = ''
  showCron.value = true
}
function openEditCron(c: CronJob) {
  editingCronId.value = c.id
  editingCron.value = c
  cronManaged.value = managedBy(c.metadata)
  cronForm.value = { app: c.application_id, name: c.name, display_name: c.display_name || '', schedule: c.schedule, image: c.image || '', registry: c.registry_id ?? null, run_as_user: c.run_as_user || '', concurrency_policy: c.concurrency_policy, enabled: c.enabled, timeout_secs: c.timeout_secs, history_limit: c.history_limit, env: (c.env ?? []).map((v) => ({ ...v })), inherit_env: c.inherit_env !== false }
  cronCommandStr.value = (c.command || []).join(' ')
  showCron.value = true
}
async function saveCron() {
  const id = currentWorkspaceId.value
  if (!id) return
  if (!cronForm.value.app) { notify.error(t('notify.jobs.selectAnApplication')); return }
  const command = splitCommand(cronCommandStr.value)
  if (command.length === 0) { notify.error(t('notify.jobs.aCommandIsRequired')); return }
  if (!cronForm.value.schedule.trim()) { notify.error(t('notify.jobs.aScheduleIsRequired')); return }
  savingCron.value = true
  const image = cronForm.value.image.trim()
  const orig = editingCron.value
  // A managed schedule only takes pause/resume, so resend what is stored rather than a re-split command.
  const input: CronJobInput = cronLocked.value && orig ? {
    application_id: orig.application_id, name: orig.name, display_name: orig.display_name, schedule: orig.schedule,
    command: orig.command, entrypoint: orig.entrypoint, image: orig.image, registry_id: orig.registry_id ?? null,
    run_as_user: orig.run_as_user || '', concurrency_policy: orig.concurrency_policy, enabled: cronForm.value.enabled,
    timeout_secs: orig.timeout_secs, history_limit: orig.history_limit,
    env: orig.env ?? [], inherit_env: orig.inherit_env !== false,
  } : {
    application_id: cronForm.value.app,
    name: cronForm.value.name, display_name: cronForm.value.display_name.trim(), schedule: cronForm.value.schedule, command,
    image: image || undefined,
    registry_id: image ? cronForm.value.registry : null,
    run_as_user: cronForm.value.run_as_user.trim(),
    concurrency_policy: cronForm.value.concurrency_policy, enabled: cronForm.value.enabled,
    timeout_secs: cronForm.value.timeout_secs, history_limit: cronForm.value.history_limit,
    env: envRows(cronForm.value.env),
    inherit_env: cronForm.value.inherit_env,
  }
  try {
    if (editingCronId.value) await jobApi.updateCronJob(id, editingCronId.value, input)
    else await jobApi.createCronJob(id, input)
    notify.success(t(editingCronId.value ? 'notify.jobs.cronJobUpdated' : 'notify.jobs.cronJobCreated'))
    showCron.value = false
    load()
  } catch (e) { notify.apiError(e) }
  finally { savingCron.value = false }
}
async function runDefinition(d: JobDefinition) {
  const id = currentWorkspaceId.value
  if (!id) return
  try { await jobApi.runDefinition(id, d.id); notify.success(t('notify.jobs.runStarted')); tab.value = 'runs'; load() }
  catch (e) { notify.apiError(e) }
}
function definitionName(defId?: number) {
  return definitions.value.find((d) => d.id === defId)?.name
}
async function runCronNow(c: CronJob) {
  const id = currentWorkspaceId.value
  if (!id) return
  try { await jobApi.runCronJobNow(id, c.id); notify.success(t('notify.jobs.runStarted')); tab.value = 'runs'; load() }
  catch (e) { notify.apiError(e) }
}

// --- Confirm dialog ---
const confirm = ref<{ title: string; message: string; run: () => Promise<void> } | null>(null)
const confirmBusy = ref(false)
function askDeleteJob(j: Job) {
  confirm.value = { title: t('confirm.title.jobs.deleteJobRun'), message: t('confirm.message.jobs.deleteJobRunThis', { id: j.id }), run: () => deleteJob(j) }
}
function askDeleteCron(c: CronJob) {
  confirm.value = { title: t('confirm.title.jobs.deleteCronjob'), message: t('confirm.message.jobs.deleteCronjobScheduledRuns', { name: c.display_name || c.name || c.schedule }), run: () => delCron(c) }
}
async function delCron(c: CronJob) {
  const id = currentWorkspaceId.value
  if (!id) return
  try { await jobApi.deleteCronJob(id, c.id); notify.success(t('notify.jobs.cronJobDeleted')); load() }
  catch (e) { notify.apiError(e) }
}
async function runConfirm() {
  if (!confirm.value) return
  confirmBusy.value = true
  try { await confirm.value.run(); confirm.value = null }
  finally { confirmBusy.value = false }
}

function cmd(c: string[]) { return (c || []).join(' ') }
const SOURCE_ICONS: Record<string, string> = {
  manual: 'mdi-hand-back-right-outline', api: 'mdi-api', scheduled: 'mdi-clock-outline', beforeRelease: 'mdi-cog-outline',
  release: 'mdi-rocket-launch-outline', gitops: 'mdi-source-branch', apply: 'mdi-console',
}
function sourceIcon(src: string) { return SOURCE_ICONS[src] || 'mdi-help-circle-outline' }
function sourceLabel(src: string) { return (SOURCES as readonly string[]).includes(src) ? t('jobs.source.' + src) : src }
function badge(s: string) {
  return s === 'succeeded' ? 'badge-success' : s === 'failed' ? 'badge-danger' : s === 'canceled' || s === 'skipped' ? 'badge-warning' : 'badge-info'
}
function when(iso?: string) { return iso ? new Date(iso).toLocaleString() : '—' }
const noApps = computed(() => apps.value.length === 0)
</script>

<template>
  <div>
    <div class="page-header">
      <div>
        <h1>{{ $t('jobs.jobs') }}</h1>
        <div class="text-muted text-sm">{{ $t('jobs.subtitle') }}</div>
      </div>
      <div class="flex items-center gap-2">
        <button v-if="ws.canEdit && tab === 'runs'" class="btn btn-primary" :disabled="noApps" @click="openRun"><span class="mdi mdi-play"></span>{{ $t('jobs.runJob') }}</button>
        <button v-if="ws.canEdit && tab === 'scheduled'" class="btn btn-primary" :disabled="noApps" @click="openCreateCron"><span class="mdi mdi-plus"></span>{{ $t('jobs.newCronjob') }}</button>
      </div>
    </div>

    <div class="tabs">
      <button class="tab" :class="{ active: tab === 'runs' }" @click="tab = 'runs'">{{ $t('jobs.runs') }}</button>
      <button class="tab" :class="{ active: tab === 'scheduled' }" @click="tab = 'scheduled'">{{ $t('jobs.scheduled') }}</button>
      <button class="tab" :class="{ active: tab === 'declared' }" @click="tab = 'declared'">{{ $t('jobs.declared') }}</button>
    </div>

    <div class="job-filters">
      <label class="job-filter">
        <span class="job-filter-label">{{ $t('jobs.app') }}</span>
        <select v-model.number="filter.app" class="form-input form-input-sm">
          <option :value="0">{{ $t('jobs.filter.allApps') }}</option>
          <option v-for="a in apps" :key="a.id" :value="a.id">{{ a.name }} · #{{ a.id }}</option>
        </select>
      </label>
      <template v-if="tab === 'runs'">
        <label class="job-filter">
          <span class="job-filter-label">{{ $t('dashboard.col.status') }}</span>
          <select v-model="filter.status" class="form-input form-input-sm">
            <option value="">{{ $t('jobs.filter.any') }}</option>
            <option v-for="st in STATUSES" :key="st" :value="st">{{ st }}</option>
          </select>
        </label>
        <label class="job-filter">
          <span class="job-filter-label">{{ $t('jobs.filter.source') }}</span>
          <select v-model="filter.source" class="form-input form-input-sm">
            <option value="">{{ $t('jobs.filter.any') }}</option>
            <option v-for="src in SOURCES" :key="src" :value="src">{{ $t('jobs.source.' + src) }}</option>
          </select>
        </label>
      </template>
      <label class="job-filter job-filter-search">
        <span class="mdi mdi-magnify"></span>
        <input v-model.trim="filter.q" class="form-input form-input-sm" :placeholder="$t('jobs.filter.search')" />
      </label>
      <button v-if="filtered" type="button" class="btn btn-ghost btn-sm" @click="clearFilters">{{ $t('jobs.filter.clear') }}</button>
    </div>

    <!-- Runs -->
    <div v-if="tab === 'runs'" class="card">
      <div v-if="shownJobs.length === 0 && filtered" class="empty-state">
        <span class="mdi mdi-filter-off-outline" style="font-size: 44px; color: var(--text-muted)"></span>
        <h3>{{ $t('jobs.filter.noMatch') }}</h3>
        <button type="button" class="btn btn-secondary mt-4" @click="clearFilters">{{ $t('jobs.filter.clear') }}</button>
      </div>
      <div v-else-if="jobs.length === 0" class="empty-state">
        <span class="mdi mdi-console-line" style="font-size: 44px; color: var(--text-muted)"></span>
        <h3>{{ $t('jobs.noRuns') }}</h3>
        <p>{{ $t('jobs.runJobHint') }}</p>
        <button v-if="ws.canEdit" class="btn btn-primary mt-4" :disabled="noApps" @click="openRun">{{ $t('jobs.runAJob') }}</button>
      </div>
      <div v-else class="table-wrapper">
        <table>
          <thead><tr>
            <SortHeader :sorter="runSorter" column="app" :label="$t('jobs.app')" />
            <th>{{ $t('jobs.command') }}</th>
            <SortHeader :sorter="runSorter" column="source" :label="$t('jobs.filter.source')" />
            <SortHeader :sorter="runSorter" column="status" :label="$t('dashboard.col.status')" />
            <SortHeader :sorter="runSorter" column="exit" :label="$t('jobs.exit')" />
            <SortHeader :sorter="runSorter" column="started_at" :label="$t('jobs.started')" />
            <th></th>
          </tr></thead>
          <tbody>
            <tr v-for="j in runSorter.sorted.value" :key="j.id">
              <td class="cell-sub">{{ j.app_name || appName(j.application_id) }}<div v-if="j.node" class="cell-sub"><span class="mdi mdi-server-network"></span> {{ j.node }}</div></td>
              <td>
                <span class="cell-title" style="font-family: monospace">{{ j.name || cmd(j.command) }}</span>
                <div v-if="j.name" class="cell-sub" style="font-family: monospace">{{ cmd(j.command) }}</div>
                <div v-if="j.status === 'pending' && j.wait_deployment_id" class="cell-sub">{{ $t('jobs.waitingForDeploy') }}</div>
                <div v-if="(j.attempt ?? 1) > 1" class="cell-sub">{{ $t('jobs.attempt', { n: j.attempt }) }}</div>
                <div v-if="j.status === 'skipped' && j.error" class="cell-sub">{{ j.error }}</div>
              </td>
              <td class="cell-sub source-cell">
                <span class="mdi" :class="sourceIcon(j.source)"></span>
                <router-link
                  v-if="j.source === 'beforeRelease' && j.deployment_id"
                  :to="{ name: 'app-detail', params: { id: j.application_id }, query: { tab: 'deployments', deployment: j.deployment_id, pane: 'pre-release' } }"
                  :title="$t('jobs.filter.openDeployment')"
                >{{ $t('jobs.source.beforeRelease') }} <span class="mdi mdi-open-in-new"></span></router-link>
                <span v-else>{{ sourceLabel(j.source) }}</span>
                <div v-if="j.job_definition_id && definitionName(j.job_definition_id) && definitionName(j.job_definition_id) !== j.name" class="cell-sub">{{ definitionName(j.job_definition_id) }}</div>
              </td>
              <td><span class="badge badge-dot" :class="badge(j.status)">{{ j.status }}</span></td>
              <td class="cell-sub">{{ j.exit_code ?? '—' }}</td>
              <td class="cell-sub">{{ when(j.started_at) }}</td>
              <td class="text-right table-actions">
                <button class="btn-icon btn-icon-muted" :title="$t('jobs.logs')" :aria-label="$t('jobs.logs')" @click="viewLogs(j)"><span class="mdi mdi-text-box-outline"></span></button>
                <button v-if="ws.canEdit && (j.status === 'running' || j.status === 'pending')" class="btn btn-sm btn-secondary" @click="cancelJob(j)">{{ $t('action.cancel') }}</button>
                <button v-else-if="ws.canEdit" class="btn-icon btn-icon-danger" :title="$t('action.delete')" :aria-label="$t('action.delete')" @click="askDeleteJob(j)"><span class="mdi mdi-delete-outline"></span></button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Declared (kind: Job) -->
    <div v-else-if="tab === 'declared'" class="card">
      <div v-if="shownDefs.length === 0 && filtered && definitions.length" class="empty-state">
        <h3>{{ $t('jobs.filter.noMatch') }}</h3>
        <button type="button" class="btn btn-secondary mt-4" @click="clearFilters">{{ $t('jobs.filter.clear') }}</button>
      </div>
      <div v-else-if="definitions.length === 0" class="empty-state">
        <span class="mdi mdi-source-branch" style="font-size: 44px; color: var(--text-muted)"></span>
        <h3>{{ $t('jobs.noDeclared') }}</h3>
        <p>{{ $t('jobs.declaredHint') }}</p>
      </div>
      <div v-else class="table-wrapper">
        <table>
          <thead><tr><th>{{ $t('jobs.app') }}</th><th>{{ $t('apps.form.name') }}</th><th>{{ $t('jobs.runPolicy') }}</th><th>{{ $t('jobs.command') }}</th><th>{{ $t('jobs.lastRun') }}</th><th></th></tr></thead>
          <tbody>
            <tr v-for="d in shownDefs" :key="d.id">
              <td class="cell-sub">{{ d.app_name || appName(d.application_id) }}</td>
              <td class="cell-title" style="font-family: monospace">{{ d.name }}</td>
              <td class="cell-sub">{{ $t('jobs.policy.' + d.run_policy) }}</td>
              <td class="cell-sub" style="font-family: monospace">{{ cmd(d.command) }}</td>
              <td>
                <span v-if="d.last_status" class="badge badge-dot" :class="badge(d.last_status)">{{ d.last_status }}</span>
                <span v-else class="cell-sub">—</span>
              </td>
              <td class="text-right table-actions">
                <button v-if="ws.canEdit" class="btn btn-sm btn-secondary" :title="$t('jobs.runAgainHint')" @click="runDefinition(d)">{{ $t('jobs.runAgain') }}</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Scheduled -->
    <div v-else class="card">
      <div v-if="shownCron.length === 0 && filtered && cronJobs.length" class="empty-state">
        <h3>{{ $t('jobs.filter.noMatch') }}</h3>
        <button type="button" class="btn btn-secondary mt-4" @click="clearFilters">{{ $t('jobs.filter.clear') }}</button>
      </div>
      <div v-else-if="cronJobs.length === 0" class="empty-state">
        <span class="mdi mdi-calendar-clock" style="font-size: 44px; color: var(--text-muted)"></span>
        <h3>{{ $t('jobs.noSchedules') }}</h3>
        <p>{{ $t('jobs.cronHint') }}</p>
        <button v-if="ws.canEdit" class="btn btn-primary mt-4" :disabled="noApps" @click="openCreateCron">{{ $t('jobs.newCronjob') }}</button>
      </div>
      <div v-else class="table-wrapper">
        <table>
          <thead><tr><th>{{ $t('jobs.app') }}</th><th>{{ $t('apps.form.name') }}</th><th>{{ $t('db.schedule') }}</th><th>{{ $t('jobs.command') }}</th><th>{{ $t('jobs.lastRun') }}</th><th>{{ $t('jobs.state') }}</th><th></th></tr></thead>
          <tbody>
            <tr v-for="c in shownCron" :key="c.id">
              <td class="cell-sub">{{ c.app_name || appName(c.application_id) }}</td>
              <td>
                <span class="cell-title">{{ c.display_name || c.name }}</span>
                <span v-if="managedBy(c.metadata)" class="badge badge-neutral" style="margin-left: 6px" :title="$t(gitopsOwned(c.metadata) ? 'jobs.managedHint' : 'jobs.applyHint')"><span class="mdi" :class="gitopsOwned(c.metadata) ? 'mdi-source-branch' : 'mdi-console'"></span>{{ managedBy(c.metadata) }}</span>
                <div v-if="c.display_name" class="cell-sub" style="font-family: monospace">{{ c.name }}</div>
              </td>
              <td class="cell-sub" style="font-family: monospace">{{ c.schedule }}</td>
              <td class="cell-sub" style="font-family: monospace">{{ cmd(c.command) }}</td>
              <td class="cell-sub">{{ when(c.last_run_at) }}</td>
              <td><span class="badge badge-dot" :class="c.enabled ? 'badge-success' : 'badge-warning'">{{ c.enabled ? $t('jobs.enabledState') : $t('db.disabled') }}</span></td>
              <td class="text-right table-actions">
                <button v-if="ws.canEdit" class="btn btn-sm btn-secondary" :title="$t('jobs.runNow')" @click="runCronNow(c)">{{ $t('jobs.runNow') }}</button>
                <button v-if="ws.canEdit" class="btn-icon btn-icon-muted" :title="$t('action.edit')" :aria-label="$t('action.edit')" @click="openEditCron(c)"><span class="mdi mdi-pencil-outline"></span></button>
                <button v-if="ws.canEdit && !gitopsOwned(c.metadata)" class="btn-icon btn-icon-danger" :title="$t('action.delete')" :aria-label="$t('action.delete')" @click="askDeleteCron(c)"><span class="mdi mdi-delete-outline"></span></button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <Teleport to="body">
      <!-- Run job modal -->
      <AppModal v-if="showRun" @close="showRun = false">
        <div class="modal-header">
          <h3>{{ $t('jobs.runAJob') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="showRun = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="run">
          <div class="modal-body">
            <div class="form-group">
              <label class="form-label">{{ $t('dashboard.col.application') }}</label>
              <select v-model="runForm.app" class="form-select" required :aria-label="$t('dashboard.col.application')">
                <option v-for="a in apps" :key="a.id" :value="a.id">{{ a.name }}</option>
              </select>
              <p class="form-hint">{{ $t('jobs.imageInheritHint') }}</p>
            </div>
            <div class="form-group">
              <label class="form-label">{{ $t('jobs.command') }}</label>
              <input v-model="runForm.command" class="form-input" placeholder="rails db:migrate" required autofocus style="font-family: monospace" :aria-label="$t('jobs.command')" />
              <p class="form-hint">{{ $t('jobs.commandHint') }}</p>
            </div>
            <div class="form-group">
              <label class="form-label">{{ $t('jobs.image') }} <span class="text-muted">{{ $t('jobs.optional') }}</span></label>
              <input v-model="runForm.image" class="form-input" :placeholder="$t('jobs.imagePlaceholder')" style="font-family: monospace" :aria-label="$t('jobs.image')" />
              <p class="form-hint">{{ $t('jobs.imageHint') }}</p>
            </div>
            <div v-if="runForm.image.trim()" class="form-group">
              <label class="form-label">{{ $t('jobs.registry') }} <span class="text-muted">{{ $t('apps.form.forPrivate') }}</span></label>
              <select v-model="runForm.registry" class="form-select" :aria-label="$t('jobs.registry')">
                <option :value="null">{{ $t('jobs.registryPublic') }}</option>
                <option v-for="r in registries" :key="r.id" :value="r.id">{{ r.name }}</option>
              </select>
            </div>
            <div class="form-group">
              <label class="form-label">{{ $t('apps.form.name') }} <span class="text-muted">{{ $t('jobs.optional') }}</span></label>
              <input v-model="runForm.name" class="form-input" placeholder="migrate" :aria-label="$t('apps.form.name')" />
            </div>
            <div class="form-group">
              <label class="form-label">{{ $t('jobs.runAsUser') }} <span class="text-muted">{{ $t('jobs.optional') }}</span></label>
              <input
                v-model="runForm.run_as_user" class="form-input" style="font-family: monospace"
                :placeholder="requireNonRoot ? '1000:1000' : $t('jobs.runAsUserPlaceholder')" :aria-label="$t('jobs.runAsUser')"
              />
              <p v-if="runUserError" class="form-hint" style="color: var(--danger)">{{ runUserError }}</p>
              <p v-else class="form-hint">
                <i18n-t keypath="jobs.runAsUserHint" tag="span"><template #cmd><code>docker run --user</code></template></i18n-t>
                <span v-if="requireNonRoot"> {{ $t('jobs.nonRootRequired') }}</span>
              </p>
            </div>
            <JobEnvEditor v-model="runForm.env" v-model:inherit="runForm.inherit_env" />
            <div class="form-group" style="margin-bottom: 0">
              <label class="form-label">{{ $t('jobs.timeoutLabel') }}</label>
              <input v-model.number="runForm.timeout" type="number" min="0" class="form-input" style="max-width: 160px" :aria-label="$t('jobs.timeoutLabel')" />
            </div>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showRun = false">{{ $t('action.cancel') }}</button>
            <button type="submit" class="btn btn-primary" :disabled="running">{{ running ? $t('migration.starting') : $t('pipelines.run') }}</button>
          </div>
        </form>
      </AppModal>

      <!-- CronJob modal -->
      <AppModal v-if="showCron" @close="showCron = false">
        <div class="modal-header">
          <h3>{{ editingCronId ? $t('jobs.editCronjob') : $t('jobs.newCronjob') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="showCron = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="saveCron">
          <div class="modal-body">
            <p v-if="cronManaged" class="form-hint" style="margin-bottom: 12px"><span class="mdi" :class="cronLocked ? 'mdi-source-branch' : 'mdi-console'"></span>{{ $t(cronLocked ? 'jobs.managedHint' : 'jobs.applyHint') }}</p>
            <fieldset :disabled="cronLocked" style="border: 0; padding: 0; margin: 0; min-width: 0">
            <div class="form-group">
              <label class="form-label">{{ $t('dashboard.col.application') }}</label>
              <select v-model="cronForm.app" class="form-select" required :disabled="!!editingCronId" :aria-label="$t('dashboard.col.application')">
                <option v-for="a in apps" :key="a.id" :value="a.id">{{ a.name }}</option>
              </select>
            </div>
            <div class="form-group">
              <label class="form-label">{{ $t('apps.form.name') }} <span class="text-muted">{{ $t('jobs.optional') }}</span></label>
              <input v-model="cronForm.name" class="form-input" placeholder="nightly-cleanup" style="font-family: monospace" :aria-label="$t('apps.form.name')" />
              <p class="form-hint">{{ $t('jobs.nameHint') }}</p>
            </div>
            <div class="form-group">
              <label class="form-label">{{ $t('jobs.displayName') }} <span class="text-muted">{{ $t('jobs.optional') }}</span></label>
              <input v-model="cronForm.display_name" class="form-input" :placeholder="$t('jobs.displayNamePlaceholder')" :aria-label="$t('jobs.displayName')" />
            </div>
            <div class="form-group">
              <label class="form-label">{{ $t('jobs.scheduleLabel') }}</label>
              <input v-model="cronForm.schedule" class="form-input" placeholder="0 3 * * *" required style="font-family: monospace; max-width: 220px" :aria-label="$t('jobs.scheduleLabel')" />
            </div>
            <div class="form-group">
              <label class="form-label">{{ $t('jobs.command') }}</label>
              <input v-model="cronCommandStr" class="form-input" placeholder="rake cleanup" required style="font-family: monospace" :aria-label="$t('jobs.command')" />
            </div>
            <div class="form-group">
              <label class="form-label">{{ $t('jobs.image') }} <span class="text-muted">{{ $t('jobs.optional') }}</span></label>
              <input v-model="cronForm.image" class="form-input" :placeholder="$t('jobs.imagePlaceholder')" style="font-family: monospace" :aria-label="$t('jobs.image')" />
            </div>
            <div v-if="cronForm.image.trim()" class="form-group">
              <label class="form-label">{{ $t('jobs.registry') }} <span class="text-muted">{{ $t('apps.form.forPrivate') }}</span></label>
              <select v-model="cronForm.registry" class="form-select" :aria-label="$t('jobs.registry')">
                <option :value="null">{{ $t('jobs.registryPublic') }}</option>
                <option v-for="r in registries" :key="r.id" :value="r.id">{{ r.name }}</option>
              </select>
            </div>
            <div class="form-group">
              <label class="form-label">{{ $t('jobs.runAsUser') }} <span class="text-muted">{{ $t('jobs.optional') }}</span></label>
              <input
                v-model="cronForm.run_as_user" class="form-input" style="font-family: monospace"
                :placeholder="requireNonRoot ? '1000:1000' : $t('jobs.runAsUserPlaceholder')" :aria-label="$t('jobs.runAsUser')"
              />
              <p v-if="cronUserError" class="form-hint" style="color: var(--danger)">{{ cronUserError }}</p>
              <p v-else class="form-hint">{{ $t('jobs.cronRunAsUserHint') }}</p>
            </div>
            <JobEnvEditor v-model="cronForm.env" v-model:inherit="cronForm.inherit_env" />
            <div class="flex items-center gap-3" style="flex-wrap: wrap">
              <label class="form-group" style="margin-bottom: 0">
                <span class="form-label">{{ $t('jobs.concurrency') }}</span>
                <select v-model="cronForm.concurrency_policy" class="form-select" style="max-width: 160px">
                  <option value="allow">{{ $t('jobs.allow') }}</option>
                  <option value="forbid">{{ $t('jobs.forbid') }}</option>
                  <option value="replace">{{ $t('jobs.replace') }}</option>
                </select>
              </label>
              <label class="form-group" style="margin-bottom: 0">
                <span class="form-label">{{ $t('jobs.timeoutShort') }}</span>
                <input v-model.number="cronForm.timeout_secs" type="number" min="0" class="form-input" style="max-width: 120px" />
              </label>
              <label class="form-group" style="margin-bottom: 0">
                <span class="form-label">{{ $t('jobs.keepLast') }}</span>
                <input v-model.number="cronForm.history_limit" type="number" min="0" class="form-input" style="max-width: 110px" />
              </label>
            </div>
            </fieldset>
            <label class="checkbox-row" style="margin-top: 12px">
              <input type="checkbox" v-model="cronForm.enabled" />{{ $t('jobs.enabled') }}</label>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showCron = false">{{ $t('action.cancel') }}</button>
            <button type="submit" class="btn btn-primary" :disabled="savingCron">{{ savingCron ? $t('action.saving') : $t('action.save') }}</button>
          </div>
        </form>
      </AppModal>

      <!-- Logs modal -->
      <AppModal v-if="logModal" max-width="720px" @close="logModal = null">
        <div class="modal-header">
          <h3>{{ $t('jobs.jobNumber', { id: logModal.id }) }} · <span class="badge badge-dot" :class="badge(logModal.status)">{{ logModal.status }}</span></h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="logModal = null"><span class="mdi mdi-close"></span></button>
        </div>
        <div class="modal-body">
          <div class="text-muted text-sm" style="margin-bottom: 8px; font-family: monospace">{{ imageRef(logModal.image) }} · {{ cmd(logModal.command) }}</div>
          <pre class="log-view">{{ logModal.logs || (logModal.status === 'pending' ? $t('jobs.waitingToStart') : $t('jobs.noOutput')) }}</pre>
          <p v-if="logModal.error" class="text-sm" style="color: var(--danger-600); margin-top: 8px">{{ logModal.error }}</p>
        </div>
      </AppModal>
    </Teleport>

    <ConfirmDialog
      :open="!!confirm"
      :title="confirm?.title ?? ''"
      :message="confirm?.message ?? ''"
      :confirm-label="$t('action.delete')"
      variant="danger"
      :busy="confirmBusy"
      @confirm="runConfirm"
      @cancel="confirm = null"
    />
  </div>
</template>

<style scoped>
.text-muted { color: var(--text-muted); }
.job-filters { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; margin-bottom: 12px; }
.job-filter { display: flex; align-items: center; gap: 6px; }
.job-filter-label { font-size: 12px; color: var(--text-muted); }
.form-input-sm { padding: 6px 10px; font-size: 13px; }
.job-filter select { min-width: 140px; }
.job-filter-search { flex: 1; min-width: 180px; max-width: 320px; }
.job-filter-search input { width: 100%; }
.source-cell { white-space: nowrap; }
.source-cell .mdi { margin-right: 4px; }
.tabs { display: flex; gap: 4px; margin-bottom: 16px; border-bottom: 1px solid var(--border-primary); }
.tab {
  padding: 8px 16px; background: none; border: none; border-bottom: 2px solid transparent;
  color: var(--text-secondary); cursor: pointer; font-size: 14px; font-family: inherit;
}
.tab.active { color: var(--primary-600); border-bottom-color: var(--primary-500); font-weight: 500; }
.log-view {
  background: var(--bg-tertiary); border-radius: 6px; padding: 12px; max-height: 50vh; overflow: auto;
  font-family: monospace; font-size: 12px; white-space: pre-wrap; word-break: break-word; margin: 0;
}
.checkbox-row { display: flex; align-items: center; gap: 6px; font-size: 14px; }
.form-hint { font-size: 12px; color: var(--text-muted); margin-top: 4px; }
</style>
