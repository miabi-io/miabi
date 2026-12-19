<script setup lang="ts">
import BetaBadge from '@/components/BetaBadge.vue'
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { storeToRefs } from 'pinia'
import { useRoute, useRouter } from 'vue-router'
import { useWorkspaceStore } from '@/stores/workspace'
import { useNotificationStore } from '@/stores/notification'
import { pipelineApi, type PipelineInput } from '@/api/pipelines'
import { appApi } from '@/api/apps'
import { gitRepositoryApi, type GitInspectResult } from '@/api/gitRepositories'
import { apiErrorMessage } from '@/api/client'
import { versioningApi, defaultSettings } from '@/api/versioning'
import VersioningSettingsForm from '@/components/VersioningSettingsForm.vue'
import VersionPolicyList from '@/components/VersionPolicyList.vue'
import { usePagination } from '@/composables/usePagination'
import Pagination from '@/components/Pagination.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import PipelineWebhookModal from './PipelineWebhookModal.vue'
import { relativeTime } from '@/utils/time'
import { fmtDateTime } from '@/utils/datetime'
import { statusMeta } from './status'
import type { PipelineDefinition, Application, GitRepository, PipelineRunEvent, VersionPolicy } from '@/api/types'
import AppModal from '@/components/AppModal.vue'

const ws = useWorkspaceStore()
const { t } = useI18n()
const notify = useNotificationStore()
const router = useRouter()
const route = useRoute()

const tab = computed<'pipelines' | 'versioning'>(() => (route.query.tab === 'versioning' ? 'versioning' : 'pipelines'))
function setTab(next: 'pipelines' | 'versioning') {
  router.replace({ query: { ...route.query, tab: next === 'pipelines' ? undefined : next } })
}
const { currentWorkspaceId } = storeToRefs(ws)

const items = ref<PipelineDefinition[]>([])
const apps = ref<Application[]>([])
const repos = ref<GitRepository[]>([])
const policies = ref<VersionPolicy[]>([])
// Mutually exclusive: each supplies the checkout, so together there is no answer to what a run clones.
type SourceKind = 'none' | 'application' | 'repository'
const sourceKind = ref<SourceKind>('none')
const loading = ref(false)
const triggering = ref<number | null>(null)

const { pageable, goToPage } = usePagination(async (page) => {
  const id = currentWorkspaceId.value
  if (!id) { items.value = []; return }
  loading.value = true
  try {
    const res = await pipelineApi.list(id, page, pageable.value.size)
    items.value = res.data.data
    pageable.value = res.data.pageable
  } catch (e) {
    notify.apiError(e)
  } finally {
    loading.value = false
  }
})
// Reload the current page after a mutation.
function reload() { goToPage(pageable.value.current_page) }

// The source pickers load once per workspace, independent of the page.
async function loadApps(id: number | null) {
  if (!id) { apps.value = []; repos.value = []; return }
  try {
    apps.value = (await appApi.list(id)).data.data ?? []
  } catch (e) {
    notify.apiError(e)
  }
  try {
    repos.value = (await gitRepositoryApi.list(id)).data.data ?? []
  } catch {
    // No repositories or no permission to list them must not break the app picker.
    repos.value = []
  }
  try {
    policies.value = (await versioningApi.list(id)).data.data ?? []
  } catch {
    policies.value = []
  }
}
watch(currentWorkspaceId, (id) => { loadApps(id); goToPage(0) }, { immediate: true })

// Live run transitions keep each row's last-run badge current.
let es: EventSource | null = null
function openStream() {
  es?.close()
  const wid = currentWorkspaceId.value
  if (!wid) return
  es = new EventSource(pipelineApi.runsStreamUrl(wid))
  es.onmessage = (e) => {
    let ev: { type?: string; data?: PipelineRunEvent }
    try { ev = JSON.parse(e.data) } catch { return }
    if (ev.type !== 'run' || !ev.data) return
    const d = ev.data
    const row = items.value.find((p) => p.id === d.pipeline_id)
    if (!row) return
    if (!row.last_run || row.last_run.id === d.run_id || d.number >= row.last_run.number) {
      row.last_run = {
        ...(row.last_run ?? { created_at: new Date().toISOString() }),
        id: d.run_id, number: d.number, status: d.status,
        started_at: d.started_at, finished_at: d.finished_at,
      } as PipelineDefinition['last_run']
    }
  }
}
openStream()
watch(currentWorkspaceId, openStream)
onBeforeUnmount(() => { es?.close(); es = null })

const showModal = ref(false)
const saving = ref(false)
const editing = ref<PipelineDefinition | null>(null)
const form = ref<PipelineInput>(emptyForm())

const sampleSpec = `apiVersion: miabi.io/v1
kind: Pipeline
metadata: { name: web }
on:
  push: { branches: [main] }
  manual: true
env:                                # applies to every step
  NODE_ENV: production
  NPM_TOKEN: \${{ secrets.NPM_TOKEN }}   # from the workspace vault
steps:
  - name: test
    image: node:20
    env:                            # step env wins over the pipeline's
      CI: "true"
    run: "npm ci && npm test"
  - name: build
    uses: build
    dockerfile: Dockerfile
  - name: scan
    image: aquasec/trivy:latest
    continue-on-error: true
    run: "TRIVY_USERNAME=$MIABI_REGISTRY_USER TRIVY_PASSWORD=$MIABI_REGISTRY_TOKEN trivy image --exit-code 1 --severity HIGH,CRITICAL $MIABI_IMAGE"
  - name: deploy
    uses: deploy
`

// Written as a constant: `${{ … }}` in a template is a Vue interpolation.
const secretRefExample = '${{ secrets.NAME }}'

function emptyForm(): PipelineInput {
  return { name: '', application_id: null, git_repository: null, branch: '', spec: sampleSpec, enabled: true, versioning: defaultSettings() }
}

// An app's images share one version sequence, so a second pipeline joins the existing policy.
const sharedPolicy = computed(() =>
  sourceKind.value === 'application' && form.value.application_id
    ? policies.value.find((p) => p.application_id === form.value.application_id) ?? null
    : null,
)
const showVersioning = computed(() => !editing.value && sourceKind.value !== 'none')

function openCreate() {
  resetInspection()
  specBeforeProbe = null
  syncWithRepo.value = true
  editing.value = null
  form.value = emptyForm()
  sourceKind.value = 'none'
  showModal.value = true
}
function openEdit(p: PipelineDefinition) {
  editing.value = p
  form.value = {
    name: p.name,
    application_id: p.application_id ?? null,
    // By name, not id: it is what the API takes, and what round-trips unchanged.
    git_repository: p.git_repository ?? null,
    branch: p.branch ?? '',
    spec: p.spec,
    enabled: p.enabled,
  }
  sourceKind.value = p.application_id ? 'application' : p.git_repository ? 'repository' : 'none'
  showModal.value = true
}

// A probe is a server-side clone, so a typed branch waits for a pause; a picked repository probes at once.
const INSPECT_DEBOUNCE_MS = 800
const inspecting = ref(false)
const inspected = ref<GitInspectResult | null>(null)
const inspectError = ref('')
// Default on: a pipeline that lives in git should stay in step with git unless the user opts out.
const syncWithRepo = ref(true)
// The spec the user had before a probe filled it in, restored when the probe no longer applies.
let specBeforeProbe: string | null = null
let inspectedKey = ''
let inspectSeq = 0
let inspectTimer: ReturnType<typeof setTimeout> | undefined

const canInspect = computed(() => showModal.value && !editing.value && sourceKind.value === 'repository' && !!form.value.git_repository)
const inspectKey = () => `${form.value.git_repository ?? ''}|${(form.value.branch ?? '').trim()}`
const repoFileFound = computed(() => canInspect.value && inspected.value?.has_pipeline === true)
const mirrorsRepoFile = computed(() => repoFileFound.value && syncWithRepo.value)

function resetInspection() {
  clearTimeout(inspectTimer)
  inspectSeq++
  inspecting.value = false
  inspected.value = null
  inspectError.value = ''
  inspectedKey = ''
  if (specBeforeProbe !== null) {
    form.value.spec = specBeforeProbe
    specBeforeProbe = null
  }
}

watch(
  () => [canInspect.value, form.value.git_repository, form.value.branch] as const,
  (now, before) => {
    clearTimeout(inspectTimer)
    if (canInspect.value && inspectKey() === inspectedKey) return
    resetInspection()
    if (!canInspect.value) return
    const pickedRepo = now[1] !== before?.[1]
    inspectTimer = setTimeout(inspectRepo, pickedRepo ? 0 : INSPECT_DEBOUNCE_MS)
  },
)

async function inspectRepo() {
  clearTimeout(inspectTimer)
  const wid = currentWorkspaceId.value
  const repo = repos.value.find((r) => r.name === form.value.git_repository)
  if (!wid || !repo || !canInspect.value) return
  const seq = ++inspectSeq
  const key = inspectKey()
  inspecting.value = true
  inspectError.value = ''
  inspected.value = null
  try {
    const result = (
      await gitRepositoryApi.inspect(wid, { git_repository_id: repo.id, git_ref: (form.value.branch ?? '').trim() || undefined })
    ).data.data ?? null
    if (seq !== inspectSeq) return
    inspected.value = result
    inspectedKey = key
    if (result?.has_pipeline && result.spec) {
      specBeforeProbe ??= form.value.spec
      form.value.spec = result.spec
      if (!form.value.name.trim() && result.pipeline_name) form.value.name = result.pipeline_name
    }
  } catch (e) {
    if (seq !== inspectSeq) return
    inspectError.value = apiErrorMessage(e, t('apps.form.inspectFailed'))
    inspectedKey = key
  } finally {
    if (seq === inspectSeq) inspecting.value = false
  }
}

// Clearing the other binding ensures the payload never carries both, which the API refuses.
watch(sourceKind, (kind) => {
  if (kind !== 'application') form.value.application_id = null
  if (kind !== 'repository') form.value.git_repository = null
})

// The worker pushes to ws_<id>/pl_<name>; the registry serves the same repository under the workspace name.
const pipelineImageHint = computed(() => `${ws.currentWorkspace?.name || `ws_${currentWorkspaceId.value ?? 0}`}/pl_${form.value.name || 'name'}`)

function repoLabel(name?: string | null) {
  if (!name) return null
  return repos.value.find((x) => x.name === name)?.display_name || name
}

// Setup information, not configuration, and a repo-owned pipeline can't open the edit form anyway.
const webhookFor = ref<PipelineDefinition | null>(null)

/** A repo-owned pipeline mirrors a file in git; its spec is read-only here. */
function isRepoOwned(p: PipelineDefinition | null) { return p?.source === 'repo' }
const editingRepoOwned = computed(() => isRepoOwned(editing.value))
function shortCommit(sha?: string) { return sha ? sha.slice(0, 7) : '' }

async function save() {
  if (!currentWorkspaceId.value) return
  saving.value = true
  try {
    if (editing.value) {
      // The backend rejects changes to a repo-owned pipeline except enabled, so send only that.
      const payload: PipelineInput = editingRepoOwned.value
        ? { name: editing.value.name, spec: '', enabled: form.value.enabled }
        : form.value
      await pipelineApi.update(currentWorkspaceId.value, editing.value.id, payload)
      notify.success(t(editingRepoOwned.value ? (form.value.enabled ? 'notify.pipelines.enabled' : 'notify.pipelines.disabled') : 'notify.pipelines.updated'))
    } else {
      const payload: PipelineInput = { ...form.value }
      if (!showVersioning.value || sharedPolicy.value) delete payload.versioning
      if (mirrorsRepoFile.value) {
        payload.from_repository = true
        payload.spec = ''
      }
      await pipelineApi.create(currentWorkspaceId.value, payload)
      notify.success(t('notify.pipelines.created'))
      loadApps(currentWorkspaceId.value)
    }
    showModal.value = false
    reload()
  } catch (e) {
    notify.apiError(e)
  } finally {
    saving.value = false
  }
}

async function trigger(p: PipelineDefinition) {
  if (!currentWorkspaceId.value) return
  triggering.value = p.id
  try {
    const run = (await pipelineApi.trigger(currentWorkspaceId.value, p.id)).data.data
    // Show it immediately and stay put; the stream takes over from here.
    p.last_run = { ...run } as PipelineDefinition['last_run']
    notify.success(t('notify.pipelines.runQueued', { name: p.name, number: run.number }), { detail: t('notify.pipelines.runQueuedDetail') })
  } catch (e) {
    notify.apiError(e, t('pipelines.triggerFailed'))
  } finally {
    triggering.value = null
  }
}

const toDelete = ref<PipelineDefinition | null>(null)
const deleting = ref(false)
async function confirmDelete() {
  if (!currentWorkspaceId.value || !toDelete.value) return
  deleting.value = true
  try {
    await pipelineApi.remove(currentWorkspaceId.value, toDelete.value.id)
    notify.success(t('notify.pipelines.deleted'))
    toDelete.value = null
    reload()
  } catch (e) {
    notify.apiError(e)
  } finally {
    deleting.value = false
  }
}

function appName(id?: number | null) {
  if (!id) return null
  return apps.value.find((a) => a.id === id)?.name ?? t('db.appNumber', { id })
}
function openRuns(p: PipelineDefinition) {
  router.push({ name: 'pipeline-runs', params: { id: p.id } })
}
function openLastRun(p: PipelineDefinition) {
  if (!p.last_run) return
  router.push({ name: 'pipeline-run', params: { id: p.id, runId: p.last_run.id } })
}
</script>

<template>
  <div>
    <div class="page-header">
      <div>
        <h1>{{ $t('pipelines.pipelines') }}<BetaBadge component="pipeline" /></h1>
        <i18n-t keypath="pipelines.subtitle" tag="p" class="subtitle"><template #kind><code>kind: Pipeline</code></template></i18n-t>
      </div>
      <button v-if="ws.canEdit && tab === 'pipelines'" class="btn btn-primary" @click="openCreate">
        <span class="mdi mdi-plus"></span>{{ $t('pipelines.newPipeline') }}</button>
    </div>

    <div class="tabs">
      <button class="tab" :class="{ active: tab === 'pipelines' }" @click="setTab('pipelines')">{{ $t('pipelines.pipelines') }}</button>
      <button class="tab" :class="{ active: tab === 'versioning' }" @click="setTab('versioning')">{{ $t('versioning.title') }}</button>
    </div>

    <VersionPolicyList v-if="tab === 'versioning'" />
    <template v-else>
      <div class="card">
        <div v-if="loading && items.length === 0" class="card-body"><span class="spinner"></span></div>
        <div v-else-if="items.length === 0" class="empty-state">
          <span class="mdi mdi-pipe" style="font-size: 44px; color: var(--text-muted)"></span>
          <h3>{{ $t('pipelines.noPipelinesYet') }}</h3>
          <p>{{ $t('pipelines.emptyHint') }}</p>
          <button v-if="ws.canEdit" class="btn btn-primary mt-4" @click="openCreate">{{ $t('pipelines.createAPipeline') }}</button>
        </div>
        <div v-else class="table-wrapper">
          <table>
            <thead><tr><th>{{ $t('pipelines.pipeline') }}</th><th>{{ $t('pipelines.source') }}</th><th>{{ $t('jobs.lastRun') }}</th><th>{{ $t('pipelines.state') }}</th><th></th></tr></thead>
            <tbody>
              <tr v-for="p in items" :key="p.id">
                <td>
                  <div class="cell-id">
                    <span class="avatar avatar-sm"><span class="mdi mdi-pipe" style="font-size: 14px"></span></span>
                    <span class="cell-text">
                      <span class="cell-title link" @click="openRuns(p)">
                        {{ p.name }}
                        <span v-if="isRepoOwned(p)" class="repo-chip" :title="$t('pipelines.specReadFrom', { path: p.source_path, ref: p.source_ref || $t('pipelines.defaultBranch') })">
                          <span class="mdi mdi-source-branch"></span>{{ $t('pipelines.fromRepo') }}</span>
                      </span>
                      <span class="cell-sub" :title="fmtDateTime(p.created_at)">{{ $t('pipelines.createdAgo', { time: relativeTime(p.created_at) }) }}</span>
                    </span>
                  </div>
                </td>
                <td>
                  <span v-if="appName(p.application_id)" class="target-chip" :title="$t('pipelines.appSourceNote')">
                    <span class="mdi mdi-application-outline"></span> {{ appName(p.application_id) }}
                  </span>
                  <span
                    v-else-if="p.git_repository"
                    class="target-chip"
                    :title="p.branch ? $t('pipelines.repoTargetBranchTitle', { branch: p.branch }) : $t('pipelines.repoTargetTitle')"
                  >
                    <span class="mdi mdi-git"></span> {{ repoLabel(p.git_repository) }}
                    <span v-if="p.branch" class="branch-chip">{{ p.branch }}</span>
                  </span>
                  <span v-else class="cell-sub" :title="$t('pipelines.noSourceNote')">—</span>
                </td>
                <td>
                  <button v-if="p.last_run" class="last-run" :title="$t('pipelines.openRunTitle', { number: p.last_run.number })" @click="openLastRun(p)">
                    <span class="badge" :class="statusMeta(p.last_run.status).badge">
                      <span class="mdi" :class="statusMeta(p.last_run.status).icon"></span> {{ statusMeta(p.last_run.status).label }}
                    </span>
                    <code v-if="p.last_run.image_tag" class="last-run-tag">{{ p.last_run.image_tag }}</code>
                    <span class="last-run-time">{{ relativeTime(p.last_run.started_at || p.last_run.created_at) }}</span>
                  </button>
                  <span v-else class="cell-sub">{{ $t('pipelines.neverRun') }}</span>
                </td>
                <td>
                  <span class="badge" :class="p.enabled ? 'badge-success' : 'badge-neutral'">{{ p.enabled ? $t('jobs.enabledState') : $t('db.disabled') }}</span>
                </td>
                <td class="text-right table-actions">
                  <button class="btn-icon btn-icon-muted" :title="$t('pipelines.viewRuns')" :aria-label="$t('pipelines.viewRuns')" @click="openRuns(p)"><span class="mdi mdi-history"></span></button>
                  <button v-if="ws.canEdit" class="btn-icon btn-icon-muted" :title="$t('jobs.runNow')" :aria-label="$t('jobs.runNow')" :disabled="triggering === p.id || !p.enabled" @click="trigger(p)">
                    <span class="mdi" :class="triggering === p.id ? 'mdi-loading mdi-spin' : 'mdi-play'"></span>
                  </button>
                  <button v-if="ws.canEdit" class="btn-icon btn-icon-muted" :title="$t('pipelines.pushWebhook')" :aria-label="$t('pipelines.pushWebhook')" @click="webhookFor = p">
                    <span class="mdi mdi-webhook"></span>
                  </button>
                  <button
                    v-if="ws.canEdit"
                    class="btn-icon btn-icon-muted"
                    :title="isRepoOwned(p) ? $t('pipelines.viewManaged') : $t('action.edit')"
                    :aria-label="isRepoOwned(p) ? $t('pipelines.view') : $t('action.edit')"
                    @click="openEdit(p)"
                  >
                    <span class="mdi" :class="isRepoOwned(p) ? 'mdi-eye-outline' : 'mdi-pencil-outline'"></span>
                  </button>
                  <button v-if="ws.canEdit" class="btn-icon btn-icon-danger" :title="$t('action.delete')" :aria-label="$t('action.delete')" @click="toDelete = p"><span class="mdi mdi-delete-outline"></span></button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <Pagination :pageable="pageable" @page="goToPage" />
    </template>

    <Teleport to="body">
      <AppModal v-if="showModal" dialog-class="modal-lg" @close="showModal = false">
        <div class="modal-header">
          <h3>{{ editing ? (editingRepoOwned ? $t('pipelines.pipeline') : $t('pipelines.editPipeline')) : $t('pipelines.newPipeline') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="showModal = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="save">
          <div class="modal-body">
            <div v-if="editingRepoOwned" class="repo-notice">
              <span class="mdi mdi-source-branch"></span>
              <div>
                <strong>{{ $t('pipelines.managedByItsRepository') }}</strong>
                <i18n-t v-if="editing?.application_id" keypath="pipelines.repoNotice" tag="span">
                  <template #path><code>{{ editing?.source_path }}</code></template>
                  <template #ref><code>{{ editing?.source_ref || $t('pipelines.defaultBranch') }}</code></template>
                  <template #app>{{ appName(editing?.application_id) || $t('pipelines.itsApplication') }}</template>
                </i18n-t>
                <i18n-t v-else keypath="pipelines.repoNoticeRepository" tag="span">
                  <template #path><code>{{ editing?.source_path }}</code></template>
                  <template #ref><code>{{ editing?.source_ref || $t('pipelines.defaultBranch') }}</code></template>
                </i18n-t>
              </div>
            </div>
            <div class="form-row">
              <div class="form-group">
                <label class="form-label">{{ $t('apps.form.name') }}</label>
                <input v-model="form.name" class="form-input" :placeholder="$t('pipelines.namePlaceholder')" required autofocus :aria-label="$t('apps.form.name')" :disabled="editingRepoOwned" />
              </div>
              <div class="form-group">
                <label class="form-label">{{ $t('pipelines.source') }}</label>
                <select v-model="sourceKind" class="form-select" :aria-label="$t('pipelines.source')" :disabled="editingRepoOwned">
                  <option value="none">{{ $t('pipelines.noneCommandsOnly') }}</option>
                  <option value="application">{{ $t('pipelines.application') }}</option>
                  <option value="repository">{{ $t('pipelines.repository') }}</option>
                </select>
              </div>
            </div>

            <!-- An application supplies checkout, image repository and deploy target; a repository only checkout and image. -->
            <div v-if="sourceKind === 'application'" class="form-group">
              <label class="form-label">{{ $t('pipelines.application') }} <span class="text-muted">{{ $t('pipelines.appHint') }}</span></label>
              <select v-model="form.application_id" class="form-select" :aria-label="$t('pipelines.application')" :disabled="editingRepoOwned">
                <option :value="null">{{ $t('pipelines.selectAnApplication') }}</option>
                <option v-for="a in apps" :key="a.id" :value="a.id">{{ a.display_name || a.name }}</option>
              </select>
            </div>

            <template v-else-if="sourceKind === 'repository'">
              <div class="form-row">
                <div class="form-group">
                  <label class="form-label">{{ $t('pipelines.repository') }}</label>
                  <!-- Bound by name: immutable, unique per workspace, and portable to manifests, the CLI and other installs. -->
                  <select v-model="form.git_repository" class="form-select" :aria-label="$t('pipelines.repository')" :disabled="editingRepoOwned">
                    <option :value="null">{{ $t('gitops.selectARepository') }}</option>
                    <option v-for="r in repos" :key="r.id" :value="r.name">{{ r.display_name || r.name }}</option>
                  </select>
                  <i18n-t v-if="!repos.length" keypath="pipelines.noRepos" tag="p" class="form-hint"><template #link><RouterLink to="/git-repositories">{{ $t('pipelines.gitRepositories') }}</RouterLink></template></i18n-t>
                </div>
                <div class="form-group">
                  <label class="form-label">{{ $t('pipelines.branch') }} <span class="text-muted">{{ $t('pipelines.optional') }}</span></label>
                  <input v-model="form.branch" class="form-input" :placeholder="inspected?.branch || 'main'" :aria-label="$t('pipelines.branch')" :disabled="editingRepoOwned" />
                  <p class="form-hint">{{ $t('pipelines.branchHint') }}</p>
                </div>
              </div>
              <i18n-t keypath="pipelines.repoSourceNote" tag="p" class="form-hint source-note">
                <template #image><code>{{ pipelineImageHint }}</code></template>
                <template #step><code>uses: deploy</code></template>
              </i18n-t>
              <template v-if="canInspect">
                <p v-if="inspecting" class="form-hint">
                  <span class="mdi mdi-loading mdi-spin"></span> {{ $t('apps.form.inspecting') }}
                </p>
                <div v-else-if="inspectError" class="inspect-error">
                  <p class="form-hint text-danger"><span class="mdi mdi-alert-circle-outline"></span> {{ inspectError }}</p>
                  <button type="button" class="btn btn-secondary btn-sm" @click="inspectRepo">
                    <span class="mdi mdi-refresh"></span> {{ $t('apps.form.inspectRetry') }}
                  </button>
                </div>
                <div v-else-if="inspected" class="inspect-result">
                  <template v-if="inspected.has_pipeline">
                    <i18n-t keypath="pipelines.repoFileFound" tag="p" class="inspect-found">
                      <template #file><code>{{ inspected.pipeline_path }}</code></template>
                      <template #ref><code>{{ inspected.branch || $t('pipelines.defaultBranch') }}</code></template>
                      <template #commit><code>{{ shortCommit(inspected.commit) }}</code></template>
                      <template #steps>{{ $t('pipelines.repoFileSteps', inspected.steps?.length ?? 0) }}</template>
                    </i18n-t>
                    <label class="inspect-toggle">
                      <input type="checkbox" v-model="syncWithRepo" />
                      <span>
                        <strong>{{ $t('pipelines.repoFileSync') }}</strong>
                        <span class="form-hint">{{ syncWithRepo ? $t('pipelines.repoFileSyncHint') : $t('pipelines.repoFileCopyHint') }}</span>
                      </span>
                    </label>
                  </template>
                  <i18n-t v-else-if="inspected.pipeline_error" keypath="pipelines.repoFileInvalid" tag="p" class="form-hint text-danger">
                    <template #file><code>{{ inspected.pipeline_path }}</code></template>
                    <template #error>{{ inspected.pipeline_error }}</template>
                  </i18n-t>
                  <i18n-t v-else keypath="pipelines.repoFileNone" tag="p" class="form-hint">
                    <template #file><code>.miabi/pipeline.yaml</code></template>
                  </i18n-t>
                </div>
              </template>
            </template>
            <div class="form-group" style="margin-bottom: 0">
              <label class="form-label">{{ $t('pipelines.pipelineSpec') }} <span class="text-muted">(kind: Pipeline)</span>
                <span v-if="editingRepoOwned || mirrorsRepoFile" class="repo-chip">
                  <span class="mdi mdi-source-branch"></span>{{ $t('pipelines.managedByRepository') }}</span>
              </label>
              <textarea
                v-model="form.spec"
                class="form-textarea code"
                rows="16"
                spellcheck="false"
                required
                :aria-label="$t('pipelines.pipelineSpec')"
                :readonly="editingRepoOwned || mirrorsRepoFile"
              ></textarea>
              <p v-if="mirrorsRepoFile" class="form-hint">{{ $t('pipelines.readOnly') }}</p>
              <p v-else-if="editingRepoOwned" class="form-hint">
                {{ $t('pipelines.readOnly') }}
                <template v-if="editing?.source_commit">{{ $t('pipelines.syncedFromCommit', { commit: shortCommit(editing.source_commit) }) }}</template>
              </p>
              <p v-else class="form-hint">
                <i18n-t keypath="pipelines.envHint" tag="span">
                  <template #env><code>env</code></template>
                  <template #stepEnv><code>env</code></template>
                  <template #secret><router-link :to="{ name: 'secrets' }">{{ $t('pipelines.workspaceSecret') }}</router-link></template>
                  <template #ref><code>{{ secretRefExample }}</code></template>
                </i18n-t>
              </p>
            </div>
            <div v-if="showVersioning" class="versioning-section">
              <h4><span class="mdi mdi-numeric"></span>{{ $t('versioning.imageVersions') }}</h4>
              <p v-if="sharedPolicy" class="form-hint">
                <i18n-t keypath="versioning.sharedPolicy" tag="span">
                  <template #app>{{ appName(form.application_id) }}</template>
                  <template #next><code>{{ sharedPolicy.next || 'run-N' }}</code></template>
                  <template #link><RouterLink :to="{ name: 'version-policy', params: { uid: sharedPolicy.uid } }">{{ $t('versioning.title') }}</RouterLink></template>
                </i18n-t>
              </p>
              <template v-else-if="form.versioning">
                <p class="form-hint">{{ $t('versioning.createHint') }}</p>
                <VersioningSettingsForm v-model="form.versioning" />
              </template>
            </div>
            <label class="check"><input type="checkbox" v-model="form.enabled" /> <span>{{ $t('jobs.enabled') }}</span></label>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showModal = false">
              {{ editingRepoOwned ? $t('shell.close') : $t('action.cancel') }}
            </button>
            <button type="submit" class="btn btn-primary" :disabled="saving || inspecting">
              {{ saving ? $t('action.saving') : editingRepoOwned ? $t('pipelines.saveEnabledState') : editing ? $t('action.save') : $t('action.create') }}
            </button>
          </div>
        </form>
      </AppModal>
    </Teleport>

    <PipelineWebhookModal :open="!!webhookFor" :pipeline="webhookFor" @close="webhookFor = null" />

    <ConfirmDialog
      :open="!!toDelete"
      :title="$t('confirm.title.deletePipeline')"
      :message="isRepoOwned(toDelete)
        ? $t('confirm.message.pipelines.deleteRepoOwned', { name: toDelete?.name, path: toDelete?.source_path })
        : $t('confirm.message.pipelines.delete', { name: toDelete?.name })"
      :confirm-label="$t('action.delete')"
      variant="danger"
      :busy="deleting"
      @confirm="confirmDelete"
      @cancel="toDelete = null"
    />
  </div>
</template>

<style scoped>
.branch-chip {
  margin-left: 4px;
  padding: 0 4px;
  border-radius: 4px;
  background: var(--bg-tertiary);
  font-family: monospace;
  font-size: 11px;
}
.source-note { margin-top: 4px; }

.subtitle { font-size: 13px; color: var(--text-muted); margin-top: 2px; }
.subtitle code { font-family: 'JetBrains Mono', monospace; }
.text-muted { color: var(--text-muted); font-weight: 400; }
.mdi-spin { animation: spin 0.8s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
.inspect-error { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; margin-bottom: 12px; }
.inspect-error .form-hint { margin: 0; }
.inspect-result { margin-bottom: 14px; padding: 12px; border: 1px solid var(--border); border-radius: 8px; background: var(--bg-secondary); }
.inspect-found { margin: 0 0 10px; font-size: 13px; }
.inspect-toggle { display: flex; gap: 8px; align-items: flex-start; font-size: 13px; cursor: pointer; }
.inspect-toggle input { margin-top: 3px; flex-shrink: 0; }
.inspect-toggle .form-hint { display: block; margin: 2px 0 0; }
.inspect-result > .form-hint { margin: 0; }
.form-row { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.check { display: flex; align-items: center; gap: 8px; font-size: 13px; margin-top: 10px; cursor: pointer; }
.link { cursor: pointer; }
.link:hover { color: var(--primary-500); }
.code { font-family: 'JetBrains Mono', monospace; font-size: 12px; line-height: 1.5; }
.form-textarea[readonly] { background: var(--bg-tertiary, rgba(127, 127, 127, 0.08)); cursor: default; }
.repo-chip {
  display: inline-flex; align-items: center; gap: 4px; font-size: 11px; font-weight: 500;
  padding: 1px 7px; border-radius: 20px; margin-left: 6px; vertical-align: middle;
  background: var(--bg-tertiary, rgba(127, 127, 127, 0.12)); color: var(--text-secondary, var(--text-muted));
}
.repo-chip .mdi { font-size: 12px; }
.repo-notice {
  display: flex; gap: 10px; align-items: flex-start; margin-bottom: 16px; padding: 12px;
  border: 1px solid var(--border); border-radius: 8px;
  background: var(--bg-tertiary, rgba(127, 127, 127, 0.08));
  font-size: 13px; line-height: 1.5; color: var(--text-secondary, var(--text-muted));
}
.repo-notice .mdi { font-size: 18px; flex-shrink: 0; }
.repo-notice code { background: var(--bg-secondary); padding: 1px 6px; border-radius: 4px; font-size: 12px; }
.form-input:disabled, .form-select:disabled { opacity: 0.65; cursor: not-allowed; }
.target-chip {
  display: inline-flex; align-items: center; gap: 5px; font-size: 12px; padding: 2px 9px;
  border-radius: 20px; background: var(--bg-tertiary, rgba(127, 127, 127, 0.12));
  color: var(--text-secondary, var(--text-muted));
}
.target-chip .mdi { font-size: 13px; }
.last-run {
  display: inline-flex; align-items: center; gap: 8px; background: none; border: none;
  padding: 0; cursor: pointer; font: inherit; color: inherit;
}
.last-run .badge .mdi { font-size: 13px; }
.last-run-time { font-size: 12px; color: var(--text-muted); }
.last-run-tag { font-family: 'JetBrains Mono', monospace; font-size: 11px; padding: 1px 6px; border-radius: 4px; background: var(--bg-tertiary, rgba(127, 127, 127, 0.12)); }
.versioning-section { margin-top: 16px; padding-top: 14px; border-top: 1px solid var(--border); }
.versioning-section h4 { display: flex; align-items: center; gap: 6px; font-size: 14px; margin: 0 0 6px; }
.last-run:hover .last-run-time { color: var(--primary-500); }
</style>
