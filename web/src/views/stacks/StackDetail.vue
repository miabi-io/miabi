<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { useWorkspaceStore } from '@/stores/workspace'
import { useImageRef } from '@/composables/useImageRef'
import { useNotificationStore } from '@/stores/notification'
import { stackApi, type StackActionResult } from '@/api/stacks'
import { appApi } from '@/api/apps'
import type { Stack, Application, StackEnvVar, AppEvent } from '@/api/types'
import { useWorkspaceStream } from '@/views/dashboard/useWorkspaceStream'
import MetadataCard from '@/components/MetadataCard.vue'
import EnvVarModal from '@/components/EnvVarModal.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import AppModal from '@/components/AppModal.vue'
import { copyLoaded } from '@/utils/clipboard'
import { useMissingSecretRefs } from '@/composables/useSecretRefs'

const route = useRoute()
const router = useRouter()
const ws = useWorkspaceStore()
const imageRef = useImageRef()
const { t } = useI18n()
const notify = useNotificationStore()

const stackId = computed(() => Number(route.params.id))
const wid = computed(() => ws.currentWorkspaceId)

const stack = ref<Stack | null>(null)
const allApps = ref<Application[]>([])
const envVars = ref<StackEnvVar[]>([])
const { missingRefsOf } = useMissingSecretRefs(envVars, wid)
const events = ref<AppEvent[]>([])
const loading = ref(false)
const showAdd = ref(false)
const showEdit = ref(false)
const showDelete = ref(false)
const busyAction = ref('')
const deleteWithApps = ref(false)
const selectedAppId = ref<number | null>(null)
const editForm = ref({ displayName: '', description: '' })
const showEnvModal = ref(false)
const editingEnvKey = ref<string | null>(null)
const envForm = ref({ key: '', value: '', secret: false })
const savingEnv = ref(false)
// Revealed secret values, keyed by variable name; mirrors the per-app reveal.
const revealedEnv = ref<Record<string, string>>({})
const revealingEnv = ref('')
const copyingEnv = ref('')
const copiedEnvKey = ref('')
const REVEAL_SECONDS = 30
const envHideTimers = new Map<string, ReturnType<typeof setTimeout>>()
const showEnvImport = ref(false)
const envImport = ref({ content: '', secret: false })
const importingEnv = ref(false)

// Apps in this workspace that are not already in this stack.
const available = computed(() => allApps.value.filter((a) => a.stack_id !== stackId.value))

// Aggregate health derived from member statuses.
const aggregate = computed(() => {
  const apps = stack.value?.apps ?? []
  const running = apps.filter((a) => a.status === 'running').length
  return { running, total: apps.length }
})
function aggregateClass() {
  const { running, total } = aggregate.value
  if (total === 0) return 'badge-neutral'
  if (running === total) return 'badge-success'
  if (running === 0) return 'badge-danger'
  return 'badge-warning'
}

// A background refresh must not blank the page behind a spinner.
async function load(silent = false) {
  if (!wid.value) return
  if (!silent) loading.value = true
  try {
    stack.value = (await stackApi.get(wid.value, stackId.value)).data.data
    allApps.value = (await appApi.list(wid.value)).data.data ?? []
    envVars.value = (await stackApi.envVars(wid.value, stackId.value)).data.data ?? []
    if (!silent) hideAllEnv()
    events.value = (await stackApi.events(wid.value, stackId.value)).data.data ?? []
  } catch (e) {
    if (!silent) notify.apiError(e)
  } finally {
    loading.value = false
  }
}

// Deploys are enqueued and the worker clears redeploy_required later, so refetch on member activity.
let memberActivity = false
const { open: openStream } = useWorkspaceStream(() => {
  if (!memberActivity) return
  memberActivity = false
  load(true)
})

watch([stackId, wid], ([, id]) => {
  load()
  openStream(id ?? null, (e) => {
    if (!(stack.value?.apps ?? []).some((a) => a.id === e.application_id)) return
    memberActivity = true
    // Prepend for immediacy; the reconcile a moment later replaces the list.
    if (!events.value.some((x) => x.id === e.id)) events.value = [e, ...events.value].slice(0, 30)
  })
}, { immediate: true })

function summarize(results: StackActionResult[], action: 'start' | 'stop' | 'restart') {
  const ok = results.filter((r) => r.status === 'ok').length
  const skipped = results.filter((r) => r.status === 'skipped').length
  const failed = results.filter((r) => r.status === 'failed').length
  const parts = [t(`stacks.result.${action}`, ok)]
  if (skipped) parts.push(t('stacks.result.skipped', { n: skipped }))
  if (failed) parts.push(t('stacks.result.failed', { n: failed }))
  notify[failed ? 'error' : 'success'](parts.join(', '))
}

async function lifecycle(action: 'start' | 'stop' | 'restart', rolling = false) {
  if (!wid.value || busyAction.value) return
  busyAction.value = rolling ? 'rolling' : action
  try {
    const results: StackActionResult[] =
      action === 'restart'
        ? (await stackApi.restart(wid.value, stackId.value, rolling)).data.data ?? []
        : (await stackApi[action](wid.value, stackId.value)).data.data ?? []
    summarize(results, action)
    load()
  } catch (e) {
    notify.apiError(e)
  } finally {
    busyAction.value = ''
  }
}

// A shared env var reaches a container only at deploy time, so earlier deploys run stale configuration.
const outdated = computed(() => (stack.value?.apps ?? []).filter((a) => a.redeploy_required))

async function deployOutdated() {
  if (!wid.value || busyAction.value) return
  busyAction.value = 'deploy-outdated'
  try {
    const results = (await stackApi.deployOutdated(wid.value, stackId.value)).data.data ?? []
    const queued = results.filter((r) => r.status === 'queued').length
    const failed = results.filter((r) => r.status === 'failed').length
    notify[failed ? 'error' : 'success'](deploySummary(queued, failed))
    load()
  } catch (e) {
    notify.apiError(e)
  } finally {
    busyAction.value = ''
  }
}

async function deployAll() {
  if (!wid.value || busyAction.value) return
  busyAction.value = 'deploy'
  try {
    const results = (await stackApi.deploy(wid.value, stackId.value)).data.data ?? []
    const queued = results.filter((r) => r.status === 'queued').length
    const failed = results.filter((r) => r.status === 'failed').length
    notify[failed ? 'error' : 'success'](deploySummary(queued, failed))
    load()
  } catch (e) {
    notify.apiError(e)
  } finally {
    busyAction.value = ''
  }
}

function deploySummary(queued: number, failed: number): string {
  const msg = t('stacks.result.deploysQueued', queued)
  return failed ? `${msg}, ${t('stacks.result.failed', { n: failed })}` : msg
}

function openEdit() {
  if (!stack.value) return
  editForm.value = {
    displayName: stack.value.display_name || stack.value.name,
    description: stack.value.description ?? '',
  }
  showEdit.value = true
}

async function saveEdit() {
  if (!wid.value) return
  try {
    await stackApi.update(wid.value, stackId.value, {
      display_name: editForm.value.displayName.trim(),
      description: editForm.value.description.trim(),
    })
    notify.success(t('notify.stacks.updated'))
    showEdit.value = false
    load()
  } catch (e) {
    notify.apiError(e)
  }
}

function openAdd() {
  selectedAppId.value = available.value[0]?.id ?? null
  showAdd.value = true
}

async function addApp() {
  if (!wid.value || !selectedAppId.value) return
  try {
    await stackApi.addApp(wid.value, stackId.value, selectedAppId.value)
    notify.success(t('notify.stacks.appAdded'))
    showAdd.value = false
    load()
  } catch (e) {
    notify.apiError(e)
  }
}

const pendingRemove = ref<Application | null>(null)
const removing = ref(false)

async function confirmRemoveApp() {
  if (!wid.value || !pendingRemove.value) return
  removing.value = true
  try {
    await stackApi.removeApp(wid.value, stackId.value, pendingRemove.value.id)
    notify.success(t('notify.stacks.appRemoved'))
    pendingRemove.value = null
    load()
  } catch (e) {
    notify.apiError(e)
  } finally {
    removing.value = false
  }
}

// Secret values aren't returned, so they're re-entered on edit.
function openEnvModal() {
  editingEnvKey.value = null
  envForm.value = { key: '', value: '', secret: false }
  showEnvModal.value = true
}
function openEnvEdit(v: StackEnvVar) {
  editingEnvKey.value = v.key
  envForm.value = { key: v.key, value: v.is_secret ? '' : v.value, secret: v.is_secret }
  showEnvModal.value = true
}

async function saveEnv(v: { key: string; value: string; secret: boolean }) {
  if (!wid.value || !v.key) return
  savingEnv.value = true
  try {
    const res = (await stackApi.setEnvVar(wid.value, stackId.value, v.key, v.value, v.secret)).data.data
    notify.success(res.message)
    showEnvModal.value = false
    envVars.value = (await stackApi.envVars(wid.value, stackId.value)).data.data ?? []
    load() // refresh the members' redeploy_required for the banner and badges
  } catch (e) {
    notify.apiError(e)
  } finally {
    savingEnv.value = false
  }
}

function hideEnv(key: string) {
  clearTimeout(envHideTimers.get(key))
  envHideTimers.delete(key)
  if (revealedEnv.value[key] === undefined) return
  const next = { ...revealedEnv.value }
  delete next[key]
  revealedEnv.value = next
}
function hideAllEnv() {
  envHideTimers.forEach((h) => clearTimeout(h))
  envHideTimers.clear()
  revealedEnv.value = {}
}
onBeforeUnmount(hideAllEnv)

async function toggleReveal(v: StackEnvVar) {
  if (revealedEnv.value[v.key] !== undefined) { hideEnv(v.key); return }
  if (!wid.value) return
  revealingEnv.value = v.key
  try {
    const value = (await stackApi.revealEnvVar(wid.value, stackId.value, v.key)).data.data.value
    revealedEnv.value = { ...revealedEnv.value, [v.key]: value }
    clearTimeout(envHideTimers.get(v.key))
    envHideTimers.set(v.key, setTimeout(() => hideEnv(v.key), REVEAL_SECONDS * 1000))
  } catch (err) {
    notify.apiError(err, t('secrets.adminOnly'))
  } finally {
    revealingEnv.value = ''
  }
}

// Secrets copy straight from the reveal endpoint so the value never has to be shown.
async function copyEnvValue(v: StackEnvVar) {
  if (copyingEnv.value === v.key || !wid.value) return
  const workspaceId = wid.value
  const cached = v.is_secret ? revealedEnv.value[v.key] : v.value
  copyingEnv.value = v.key
  try {
    const ok = await copyLoaded(async () =>
      cached ?? (await stackApi.revealEnvVar(workspaceId, stackId.value, v.key)).data.data.value)
    if (!ok) { notify.error(t('notify.common.copyFailedSelectAndCopy')); return }
    copiedEnvKey.value = v.key
    setTimeout(() => { if (copiedEnvKey.value === v.key) copiedEnvKey.value = '' }, 1500)
  } catch (err) {
    notify.apiError(err, t('secrets.adminOnly'))
  } finally {
    copyingEnv.value = ''
  }
}

async function deleteEnv(key: string) {
  if (!wid.value) return
  try {
    await stackApi.deleteEnvVar(wid.value, stackId.value, key)
    envVars.value = envVars.value.filter((v) => v.key !== key)
    load()
  } catch (e) {
    notify.apiError(e)
  }
}

async function importEnv() {
  if (!wid.value || !envImport.value.content.trim()) return
  importingEnv.value = true
  try {
    const res = (await stackApi.importEnvVars(wid.value, stackId.value, envImport.value.content, envImport.value.secret)).data.data
    const pending = res?.apps_pending_redeploy ?? 0
    const imported = res?.imported ?? 0
    const msg = t('notify.common.varsImported', imported)
    notify.success(pending ? `${msg} — ${t('notify.stacks.appsPendingRedeploy', pending)}` : msg)
    showEnvImport.value = false
    envImport.value = { content: '', secret: false }
    envVars.value = (await stackApi.envVars(wid.value, stackId.value)).data.data ?? []
    load()
  } catch (e) {
    notify.apiError(e)
  } finally {
    importingEnv.value = false
  }
}

async function confirmDelete() {
  if (!wid.value) return
  try {
    await stackApi.remove(wid.value, stackId.value, deleteWithApps.value)
    notify.success(t(deleteWithApps.value ? 'notify.stacks.deletedWithApps' : 'notify.stacks.deleted'))
    router.push('/stacks')
  } catch (e) {
    notify.apiError(e)
  }
}

function badge(status: string) {
  return status === 'running' ? 'badge-success' : status === 'failed' ? 'badge-danger' : ['deploying', 'stopping', 'deleting'].includes(status) ? 'badge-warning' : 'badge-neutral'
}
function eventIcon(type: string): string {
  if (type.startsWith('deploy')) return 'mdi-rocket-launch-outline'
  if (type.startsWith('rollback')) return 'mdi-backup-restore'
  if (type.startsWith('release')) return 'mdi-tag-outline'
  if (type === 'container.died' || type === 'container.oom') return 'mdi-alert-circle-outline'
  if (type.startsWith('container')) return 'mdi-cube-outline'
  if (type.startsWith('env')) return 'mdi-tune-variant'
  return 'mdi-circle-small'
}
function relTime(ts: string): string {
  const s = Math.round((Date.now() - new Date(ts).getTime()) / 1000)
  if (s < 60) return t('db.ago.seconds', { n: s })
  const m = Math.round(s / 60)
  if (m < 60) return t('db.ago.minutes', { n: m })
  const h = Math.round(m / 60)
  if (h < 24) return t('db.ago.hours', { n: h })
  return new Date(ts).toLocaleString()
}
const appName = (id: number) => allApps.value.find((a) => a.id === id)?.name ?? t('db.appNumber', { id })
</script>

<template>
  <div v-if="stack">
    <div class="page-header">
      <div>
        <button class="btn btn-ghost btn-sm" @click="router.push('/stacks')">
          <span class="mdi mdi-arrow-left"></span>{{ $t('stacks.stacks') }}</button>
        <h1 style="margin-top: 8px">
          {{ stack.display_name || stack.name }}
          <span class="badge" :class="aggregateClass()" style="margin-left: 8px; vertical-align: middle">
            {{ $t('dashboard.stackRunning', { running: aggregate.running, total: aggregate.total }) }}
          </span>
        </h1>
        <div class="text-muted text-sm">{{ stack.description || $t('stacks.noDescription') }}</div>
        <div class="text-muted text-sm">
          <code>{{ stack.name }}</code> {{ $t('stacks.dockerProject') }} <code>{{ stack.docker_name }}</code>
        </div>
      </div>
      <div class="flex items-center gap-2">
        <template v-if="ws.canEdit && stack.apps && stack.apps.length">
          <button class="btn btn-primary btn-sm" :disabled="!!busyAction" @click="deployAll">
            <span class="mdi mdi-rocket-launch-outline"></span> {{ busyAction === 'deploy' ? $t('stacks.deploying') : $t('stacks.deployAll') }}
          </button>
          <button class="btn btn-secondary btn-sm" :disabled="!!busyAction" @click="lifecycle('start')">
            <span class="mdi mdi-play"></span> {{ busyAction === 'start' ? $t('migration.starting') : $t('db.start') }}
          </button>
          <button class="btn btn-secondary btn-sm" :disabled="!!busyAction" @click="lifecycle('stop')">
            <span class="mdi mdi-stop"></span> {{ busyAction === 'stop' ? $t('stacks.stopping') : $t('action.stop') }}
          </button>
          <button class="btn btn-secondary btn-sm" :disabled="!!busyAction" @click="lifecycle('restart')">
            <span class="mdi mdi-restart"></span> {{ busyAction === 'restart' ? $t('stacks.restarting') : $t('action.restart') }}
          </button>
          <button class="btn btn-secondary btn-sm" :disabled="!!busyAction" :title="$t('stacks.rollingRestart')" @click="lifecycle('restart', true)">
            <span class="mdi mdi-sync"></span> {{ busyAction === 'rolling' ? $t('stacks.rollingBusy') : $t('appDetail.strategy.rolling') }}
          </button>
          <span class="header-divider"></span>
        </template>
        <button v-if="ws.canEdit" class="btn btn-secondary btn-sm" @click="openEdit">{{ $t('action.edit') }}</button>
        <button v-if="ws.canEdit" class="btn btn-danger btn-sm" @click="deleteWithApps = false; showDelete = true">{{ $t('action.delete') }}</button>
      </div>
    </div>

    <div class="card">
      <div class="card-header flex items-center justify-between">
        <h3>{{ $t('stacks.applications') }}</h3>
        <button v-if="ws.canEdit" class="btn btn-primary btn-sm" @click="openAdd" :disabled="available.length === 0">
          <span class="mdi mdi-plus"></span>{{ $t('stacks.addApplication') }}</button>
      </div>
      <div v-if="outdated.length" class="stale-banner">
        <span class="mdi mdi-alert-outline"></span>
        <span class="stale-text">
          <i18n-t keypath="stacks.outdatedBanner" :plural="outdated.length" tag="span">
            <template #n><strong>{{ outdated.length }}</strong></template>
          </i18n-t>
        </span>
        <button
          v-if="ws.canEdit"
          class="btn btn-sm btn-primary"
          :disabled="!!busyAction"
          @click="deployOutdated"
        >
          {{ busyAction === 'deploy-outdated' ? $t('stacks.deploying') : $t('stacks.redeployN', { n: outdated.length }) }}
        </button>
      </div>

      <div v-if="loading && !stack.apps" class="card-body"><span class="spinner"></span></div>
      <div v-else-if="!stack.apps || stack.apps.length === 0" class="empty-state">
        <span class="mdi mdi-cube-outline" style="font-size: 44px; color: var(--text-muted)"></span>
        <h3>{{ $t('stacks.noApps') }}</h3>
        <p>{{ $t('stacks.addAppHint') }}</p>
      </div>
      <div v-else class="table-wrapper">
        <table>
          <thead><tr><th>{{ $t('stacks.application') }}</th><th>{{ $t('stacks.source') }}</th><th>{{ $t('dashboard.col.status') }}</th><th></th></tr></thead>
          <tbody>
            <tr v-for="a in stack.apps" :key="a.id" class="row-clickable" @click="router.push(`/apps/${a.id}`)">
              <td>
                <div class="cell-id">
                  <span class="avatar avatar-sm">{{ (a.display_name || a.name).charAt(0).toUpperCase() }}</span>
                  <span class="cell-text">
                    <span class="cell-title">
                      {{ a.display_name || a.name }}
                      <span
                        v-if="a.redeploy_required"
                        class="badge badge-warning"
                        :title="$t('stacks.redeployHint')"
                      >
                        <span class="mdi mdi-alert-outline"></span>{{ $t('stacks.redeployRequired') }}</span>
                    </span>
                    <span class="cell-sub">{{ a.name }}</span>
                  </span>
                </div>
              </td>
              <td class="cell-sub">{{ a.source_type === 'git' ? a.git_repo : `${a.image}:${a.tag || 'latest'}` }}</td>
              <td><span class="badge badge-dot" :class="badge(a.status)">{{ a.status }}</span></td>
              <td class="text-right" @click.stop>
                <button v-if="ws.canEdit" class="btn-icon btn-icon-danger" :title="$t('stacks.removeFromStack')" :aria-label="$t('stacks.removeFromStack')" @click="pendingRemove = a">
                  <span class="mdi mdi-link-variant-off"></span>
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Shared environment variables -->
    <div class="card" style="margin-top: 20px">
      <div class="card-header">
        <h3>{{ $t('stacks.sharedEnvironment') }}</h3>
        <div class="flex items-center gap-2">
          <button v-if="ws.canEdit" class="btn btn-secondary btn-sm" @click="showEnvImport = true"><span class="mdi mdi-import"></span>{{ $t('stacks.importEnv') }}</button>
          <button v-if="ws.canEdit" class="btn btn-primary btn-sm" @click="openEnvModal"><span class="mdi mdi-plus"></span>{{ $t('stacks.addVariable') }}</button>
        </div>
      </div>
      <div class="card-body">
        <p class="text-muted text-sm" style="margin-top: 0">{{ $t('stacks.sharedEnvHint') }}</p>
        <table v-if="envVars.length" style="margin-bottom: 12px">
          <tbody>
            <tr v-for="v in envVars" :key="v.id">
              <td class="cell-title" style="font-family: monospace">
                {{ v.key }}
                <span v-if="v.is_secret" class="badge badge-neutral env-tag" :title="$t('stacks.encryptedAtRest')">
                  <span class="mdi mdi-lock-outline"></span>{{ $t('stacks.secret') }}</span>
                <!-- An app's own variable wins, so a shared value may never reach the app it was meant for. -->
                <RouterLink v-if="missingRefsOf(v).length" to="/secrets" class="badge badge-danger env-tag"
                  :title="$t('appDetail.env.missingSecretHint', { names: missingRefsOf(v).join(', ') })">
                  <span class="mdi mdi-alert-outline"></span>{{ $t('appDetail.env.missingSecret', missingRefsOf(v).length) }}</RouterLink>
                <span
                  v-if="v.overridden_by?.length"
                  class="badge badge-warning env-tag"
                  :title="$t('stacks.overriddenByTitle', { apps: v.overridden_by.join(', '), key: v.key })"
                >
                  <span class="mdi mdi-arrow-down-bold-outline"></span>
                  {{ $t('stacks.overriddenIn', { apps: v.overridden_by.join(', ') }) }}
                </span>
              </td>
              <td class="cell-sub" style="font-family: monospace">
                <template v-if="v.is_secret">
                  <code v-if="revealedEnv[v.key] !== undefined"
                    :title="$t('secrets.autoHideHint', { seconds: REVEAL_SECONDS })">{{ revealedEnv[v.key] }}</code>
                  <span v-else class="env-mask" :aria-label="$t('stacks.hiddenSecretValue')"
                    :title="ws.isWorkspaceAdmin ? undefined : $t('secrets.adminOnly')">••••••••</span>
                </template>
                <code v-else>{{ v.value }}</code>
              </td>
              <td class="text-right" style="white-space: nowrap">
                <button
                  v-if="v.is_secret && ws.isWorkspaceAdmin"
                  class="btn-icon btn-icon-muted"
                  :title="$t(revealedEnv[v.key] !== undefined ? 'appDetail.hideValue' : 'appDetail.revealValue')"
                  :aria-label="$t(revealedEnv[v.key] !== undefined ? 'appDetail.hideValue' : 'appDetail.revealValue')"
                  :aria-pressed="revealedEnv[v.key] !== undefined"
                  :disabled="revealingEnv === v.key"
                  @click="toggleReveal(v)"
                >
                  <span class="mdi" :class="revealingEnv === v.key ? 'mdi-loading mdi-spin' : (revealedEnv[v.key] !== undefined ? 'mdi-eye-off-outline' : 'mdi-eye-outline')"></span>
                </button>
                <button
                  v-if="!v.is_secret || ws.isWorkspaceAdmin"
                  class="btn-icon btn-icon-muted"
                  :title="$t(copiedEnvKey === v.key ? 'notify.common.copied' : 'appDetail.copyValue')"
                  :aria-label="$t(copiedEnvKey === v.key ? 'notify.common.copied' : 'appDetail.copyValue')"
                  :disabled="copyingEnv === v.key"
                  @click="copyEnvValue(v)"
                >
                  <span class="mdi" :class="copyingEnv === v.key ? 'mdi-loading mdi-spin' : (copiedEnvKey === v.key ? 'mdi-check text-success' : 'mdi-content-copy')"></span>
                </button>
                <button v-if="ws.canEdit" class="btn-icon btn-icon-muted" :title="$t('action.edit')" :aria-label="$t('action.edit')" @click="openEnvEdit(v)"><span class="mdi mdi-pencil-outline"></span></button>
                <button v-if="ws.canEdit" class="btn-icon btn-icon-danger" :title="$t('action.delete')" :aria-label="$t('action.delete')" @click="deleteEnv(v.key)"><span class="mdi mdi-delete-outline"></span></button>
              </td>
            </tr>
          </tbody>
        </table>
        <p v-if="!envVars.length" class="text-muted text-sm" style="margin-bottom: 0">{{ $t('stacks.noSharedVars') }}</p>
      </div>
    </div>

    <MetadataCard :metadata="stack.metadata" :title="$t('stacks.metadata')" style="margin-top: 20px" />

    <MetadataCard :metadata="stack.annotations" :title="$t('stacks.annotations')" :reserved="false" style="margin-top: 20px" />

    <!-- Activity feed -->
    <div class="card" style="margin-top: 20px">
      <div class="card-header"><h3>{{ $t('stacks.activity') }}</h3></div>
      <div v-if="events.length === 0" class="empty-state" style="padding: 28px">
        <span class="mdi mdi-timeline-text-outline" style="font-size: 32px; color: var(--text-muted)"></span>
        <p>{{ $t('dashboard.events.empty') }}</p>
      </div>
      <ul v-else class="timeline">
        <li v-for="e in events" :key="e.id" class="event row-clickable" @click="router.push(`/apps/${e.application_id}`)">
          <span class="event-icon" :class="`sev-${e.severity}`"><span class="mdi" :class="eventIcon(e.type)"></span></span>
          <div class="event-body">
            <div class="event-row">
              <span class="event-msg">{{ imageRef(e.message) || e.type }}</span>
              <span class="event-time">{{ relTime(e.created_at) }}</span>
            </div>
            <span class="event-type">{{ appName(e.application_id) }} · {{ e.type }}</span>
          </div>
        </li>
      </ul>
    </div>

    <Teleport to="body">
      <EnvVarModal
        :open="showEnvModal"
        :editing-key="editingEnvKey"
        :initial="envForm"
        :saving="savingEnv"
        :apply-note="$t('stacks.envApplyNote')"
        @close="showEnvModal = false"
        @save="saveEnv"
      />

      <AppModal v-if="showAdd" @close="showAdd = false">
        <div class="modal-header">
          <h3>{{ $t('stacks.addApplication') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="showAdd = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="addApp">
          <div class="modal-body">
            <div class="form-group" style="margin-bottom: 0">
              <label class="form-label">{{ $t('stacks.application') }}</label>
              <select v-model="selectedAppId" class="form-select" :aria-label="$t('stacks.application')">
                <option v-for="a in available" :key="a.id" :value="a.id">{{ a.name }}</option>
              </select>
              <p class="form-hint">{{ $t('stacks.labelsHint') }}</p>
            </div>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showAdd = false">{{ $t('action.cancel') }}</button>
            <button type="submit" class="btn btn-primary" :disabled="!selectedAppId">{{ $t('stacks.add') }}</button>
          </div>
        </form>
      </AppModal>

      <AppModal v-if="showEdit" @close="showEdit = false">
        <div class="modal-header">
          <h3>{{ $t('stacks.editStack') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="showEdit = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="saveEdit">
          <div class="modal-body">
            <div class="form-group">
              <label class="form-label">{{ $t('oauth.displayName') }}</label>
              <input v-model="editForm.displayName" class="form-input" :aria-label="$t('oauth.displayName')" autofocus />
              <p class="form-hint">{{ $t('stacks.displayNameHint') }}</p>
            </div>
            <!-- The name derives the Compose project, Docker network and GitOps match key, so it is shown read-only. -->
            <div class="form-group">
              <label class="form-label">{{ $t('apps.form.name') }}</label>
              <input :value="stack.name" class="form-input" :aria-label="$t('apps.form.name')" readonly disabled
                style="font-family: monospace" />
              <i18n-t keypath="stacks.nameHint" tag="p" class="form-hint"><template #project><code>{{ stack.docker_name }}</code></template></i18n-t>
            </div>
            <div class="form-group" style="margin-bottom: 0">
              <label class="form-label">{{ $t('plans.description') }} <span class="text-muted">{{ $t('stacks.optional') }}</span></label>
              <input v-model="editForm.description" class="form-input" :aria-label="$t('plans.description')" />
            </div>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showEdit = false">{{ $t('action.cancel') }}</button>
            <button type="submit" class="btn btn-primary">{{ $t('action.save') }}</button>
          </div>
        </form>
      </AppModal>

      <AppModal v-if="showEnvImport" max-width="560px" @close="showEnvImport = false">
        <div class="modal-header">
          <h3>{{ $t('stacks.importSharedEnv') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="showEnvImport = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="importEnv">
          <div class="modal-body">
            <div class="form-group">
              <label class="form-label">{{ $t('stacks.pasteKeyValueLines') }}</label>
              <textarea v-model="envImport.content" class="form-input" rows="10" spellcheck="false" style="font-family: monospace; font-size: 12px" :placeholder="$t('stacks.envImportPlaceholder')" :aria-label="$t('stacks.pasteKeyValueLines')" required></textarea>
            </div>
            <label class="checkbox-label" style="margin-bottom: 0"><input type="checkbox" v-model="envImport.secret" />{{ $t('stacks.markAllSecrets') }}</label>
            <p class="form-hint">{{ $t('stacks.envImportHint') }}</p>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showEnvImport = false">{{ $t('action.cancel') }}</button>
            <button type="submit" class="btn btn-primary" :disabled="importingEnv">{{ importingEnv ? $t('marketplace.importing') : $t('marketplace.import') }}</button>
          </div>
        </form>
      </AppModal>

      <AppModal v-if="showDelete" @close="showDelete = false">
        <div class="modal-header">
          <h3>{{ $t('stacks.deleteStack') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="showDelete = false"><span class="mdi mdi-close"></span></button>
        </div>
        <div class="modal-body">
          <i18n-t keypath="marketplace.deleteTitle" tag="p"><template #name><strong>{{ stack.name }}</strong></template></i18n-t>
          <label class="checkbox-label" style="margin-top: 8px">
            <input type="checkbox" v-model="deleteWithApps" />
            {{ $t('stacks.alsoDeleteApps', stack.apps?.length ?? 0) }}
          </label>
          <p class="text-muted text-sm">{{ deleteWithApps ? $t('stacks.deleteWithAppsHint') : $t('stacks.detachAppsHint') }}</p>
        </div>
        <div class="modal-footer">
          <button type="button" class="btn btn-secondary" @click="showDelete = false">{{ $t('action.cancel') }}</button>
          <button type="button" class="btn btn-danger" @click="confirmDelete">{{ deleteWithApps ? $t('stacks.deleteStackAndApps') : $t('stacks.deleteStack') }}</button>
        </div>
      </AppModal>
    </Teleport>

    <ConfirmDialog
      :open="!!pendingRemove"
      :title="$t('confirm.title.removeApplication')"
      :message="pendingRemove ? $t('confirm.message.stackDetail.removeNameFromThis', { name: pendingRemove.name }) : ''"
      :confirm-label="$t('action.remove')"
      variant="danger"
      :busy="removing"
      @confirm="confirmRemoveApp"
      @cancel="pendingRemove = null"
    />
  </div>
</template>

<style scoped>
.env-tag {
  margin-left: 6px;
  font-family: var(--font-sans, sans-serif);
  font-weight: 500;
  vertical-align: middle;
}

.stale-banner {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 16px;
  border-bottom: 1px solid var(--border-primary);
  background: var(--warning-50, var(--bg-secondary));
  font-size: 13px;
  color: var(--text-primary);
}

.stale-banner > .mdi {
  font-size: 18px;
  color: var(--warning-600);
  flex-shrink: 0;
}

.stale-text {
  flex: 1;
}

.text-muted { color: var(--text-muted); }
.text-success { color: var(--success-500, #22c55e); }
.env-mask { letter-spacing: 2px; color: var(--text-muted); user-select: none; }
.header-divider { width: 1px; height: 22px; background: var(--border-secondary); margin: 0 4px; }
.form-hint code { background: var(--bg-tertiary); padding: 1px 6px; border-radius: 4px; }
code { background: var(--bg-tertiary); padding: 1px 6px; border-radius: 4px; font-size: 12px; }
.timeline { list-style: none; margin: 0; padding: 8px 0; }
.event { display: flex; gap: 12px; padding: 10px 20px; }
.event + .event { border-top: 1px solid var(--border-secondary); }
.event-icon {
  flex-shrink: 0; width: 30px; height: 30px; border-radius: 50%;
  display: inline-flex; align-items: center; justify-content: center; font-size: 16px;
  background: var(--bg-tertiary); color: var(--text-secondary);
}
.event-icon.sev-warning { background: var(--warning-50); color: var(--warning-600); }
.event-icon.sev-error { background: var(--danger-50); color: var(--danger-600); }
.event-body { flex: 1; min-width: 0; }
.event-row { display: flex; align-items: baseline; justify-content: space-between; gap: 10px; }
.event-msg { font-size: 14px; color: var(--text-primary); }
.event-time { flex-shrink: 0; font-size: 12px; color: var(--text-muted); font-variant-numeric: tabular-nums; }
.event-type { font-size: 11px; color: var(--text-muted); font-family: monospace; }
</style>
