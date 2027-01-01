<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { storeToRefs } from 'pinia'
import { useWorkspaceStore } from '@/stores/workspace'
import { useNotificationStore } from '@/stores/notification'
import AppModal from '@/components/AppModal.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import { copyText } from '@/utils/clipboard'
import { runnerApi, adminRunnerApi, type Runner } from '@/api/runners'

const route = useRoute()
const router = useRouter()
const ws = useWorkspaceStore()
const { currentWorkspaceId } = storeToRefs(ws)
const { t } = useI18n()
const notify = useNotificationStore()

const isAdmin = computed(() => !!route.meta.admin)
const rid = computed(() => Number(route.params.id))
const listPath = computed(() => (isAdmin.value ? '/admin/runners' : '/runners'))
// The license only caps how many shared runners are registered, not managing existing ones.
const canEdit = computed(() => (isAdmin.value ? true : ws.canEdit))

const runner = ref<Runner | null>(null)
const loading = ref(false)

async function load() {
  loading.value = true
  try {
    runner.value = isAdmin.value
      ? (await adminRunnerApi.get(rid.value)).data.data
      : (await runnerApi.get(currentWorkspaceId.value ?? 0, rid.value)).data.data
  } catch (e) {
    notify.apiError(e)
    router.replace(listPath.value)
  } finally {
    loading.value = false
  }
}
onMounted(load)

// --- display helpers ---
function fmtDateTime(s?: string | null): string {
  return s ? new Date(s).toLocaleString() : '—'
}
function ago(s?: string | null): string {
  if (!s) return ''
  const d = Date.now() - new Date(s).getTime()
  if (d < 60_000) return t('db.ago.justNow')
  if (d < 3_600_000) return t('db.ago.minutes', { n: Math.floor(d / 60_000) })
  if (d < 86_400_000) return t('db.ago.hours', { n: Math.floor(d / 3_600_000) })
  return t('db.ago.days', { n: Math.floor(d / 86_400_000) })
}
const platform = computed(() => {
  const r = runner.value
  if (!r) return '—'
  return [r.os, r.arch].filter(Boolean).join('/') || '—'
})
const statusBadge = computed(() => {
  const r = runner.value
  if (!r) return { text: '—', cls: 'badge-neutral' }
  if (!r.enabled) return { text: t('db.disabled'), cls: 'badge-danger' }
  if (r.cordoned) return { text: t('runners.state.cordoned'), cls: 'badge-warning' }
  if (r.connected || r.status === 'online') return { text: t('runners.state.online'), cls: 'badge-success badge-dot' }
  return { text: t('runners.state.offline'), cls: 'badge-neutral' }
})

// --- actions ---
const busy = ref(false)
async function toggleCordon() {
  const r = runner.value
  if (!r) return
  busy.value = true
  try {
    const updated = isAdmin.value
      ? (await adminRunnerApi.cordon(r.id, !r.cordoned)).data.data
      : (await runnerApi.cordon(currentWorkspaceId.value ?? 0, r.id, !r.cordoned)).data.data
    runner.value = updated
    notify.success(r.cordoned ? t('notify.runners.resumed') : t('notify.runners.cordoned'))
  } catch (e) {
    notify.apiError(e)
  } finally {
    busy.value = false
  }
}

const showUpgrade = ref(false)
async function copy(text: string) {
  if (await copyText(text)) notify.success(t('notify.common.copied'))
  else notify.error(t('notify.common.copyFailedSelectAndCopy'))
}

const confirmingDelete = ref(false)
const deleting = ref(false)
async function remove() {
  const r = runner.value
  if (!r) return
  deleting.value = true
  try {
    if (isAdmin.value) await adminRunnerApi.remove(r.id)
    else await runnerApi.remove(currentWorkspaceId.value ?? 0, r.id)
    notify.success(t('notify.runners.deleted'))
    router.replace(listPath.value)
  } catch (e) {
    notify.apiError(e)
  } finally {
    deleting.value = false
    confirmingDelete.value = false
  }
}
</script>

<template>
  <div>
    <div v-if="loading && !runner" class="loading-page"><span class="spinner"></span></div>

    <template v-else-if="runner">
      <div class="page-header">
        <div class="header-left">
          <button class="btn-icon btn-icon-muted" :title="$t('runners.backToRunners')" :aria-label="$t('runners.backToRunners')" @click="router.push(listPath)">
            <span class="mdi mdi-arrow-left"></span>
          </button>
          <div class="header-title">
            <h1>
              {{ runner.display_name || runner.name }}
              <span class="badge" :class="statusBadge.cls">{{ statusBadge.text }}</span>
            </h1>
            <span class="subline">{{ runner.name }} · {{ runner.scope === 'shared' ? $t('runners.scopeShared') : $t('runners.scopeWorkspace') }}</span>
          </div>
        </div>
        <div v-if="canEdit" class="header-actions">
          <button class="btn btn-secondary btn-sm" :disabled="busy" @click="toggleCordon">
            {{ runner.cordoned ? $t('routes.flow.rollout.resume') : $t('runners.cordon') }}
          </button>
          <button class="btn btn-danger btn-sm" @click="confirmingDelete = true">{{ $t('action.delete') }}</button>
        </div>
      </div>

      <div class="card">
        <div class="card-body">
          <dl class="detail-grid">
            <div><dt>{{ $t('dashboard.col.status') }}</dt><dd><span class="badge" :class="statusBadge.cls">{{ statusBadge.text }}</span></dd></div>
            <div><dt>{{ $t('runners.remoteIp') }}</dt><dd><code v-if="runner.remote_ip">{{ runner.remote_ip }}</code><span v-else class="text-muted">—</span></dd></div>
            <div>
              <dt>{{ $t('runners.lastConnection') }}</dt>
              <dd>{{ fmtDateTime(runner.last_seen_at) }} <span v-if="runner.last_seen_at" class="text-muted">({{ ago(runner.last_seen_at) }})</span></dd>
            </div>
            <div><dt>{{ $t('dashboard.col.created') }}</dt><dd>{{ fmtDateTime(runner.created_at) }}</dd></div>
            <div><dt>{{ $t('runners.platform') }}</dt><dd>{{ platform }}</dd></div>
            <div>
              <dt>{{ $t('runners.version') }}</dt>
              <dd>
                {{ runner.version || '—' }}
                <span v-if="runner.latest_version" class="badge" :class="runner.update_security ? 'badge-danger' : 'badge-info'"><template v-if="runner.update_security">{{ $t('adminLayout.securityRelease') }} · </template>{{ $t('runners.updateAvailable', { version: runner.latest_version }) }}</span>
                <button v-if="canEdit && runner.upgrade_command" type="button" class="upgrade-link" @click="showUpgrade = true">{{ $t('runners.upgrade') }}</button>
              </dd>
            </div>
            <div><dt>{{ $t('runners.features') }}</dt><dd>{{ runner.features?.length ? runner.features.join(', ') : '—' }}</dd></div>
            <div><dt>{{ $t('runners.concurrency') }}</dt><dd>{{ $t('runners.jobCount', runner.concurrency) }}</dd></div>
            <div><dt>{{ $t('jobs.enabled') }}</dt><dd>{{ runner.enabled ? $t('runners.yes') : $t('appDetail.restart.no') }}</dd></div>
            <div class="detail-wide">
              <dt>{{ $t('runners.labels') }}</dt>
              <dd>
                <template v-if="runner.labels && runner.labels.length">
                  <span v-for="l in runner.labels" :key="l" class="badge badge-neutral" style="margin-right: 4px">{{ l }}</span>
                </template>
                <span v-else class="text-muted">{{ $t('runners.none') }}</span>
              </dd>
            </div>
          </dl>
        </div>
      </div>
    </template>

    <Teleport to="body">
      <AppModal v-if="showUpgrade && runner?.upgrade_command" max-width="680px" @close="showUpgrade = false">
        <div class="modal-header">
          <h3>{{ $t('runners.upgradeTitle') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="showUpgrade = false"><span class="mdi mdi-close"></span></button>
        </div>
        <div class="modal-body">
          <p class="text-muted upgrade-text">{{ $t('runners.upgradeHint') }}</p>
          <pre class="code-block upgrade-command">{{ runner.upgrade_command }}</pre>
          <p class="text-muted upgrade-text"><span class="mdi mdi-information-outline"></span> {{ $t('runners.upgradeNote') }}</p>
        </div>
        <div class="modal-footer">
          <button type="button" class="btn btn-secondary" @click="copy(runner.upgrade_command)">{{ $t('runners.copyCommand') }}</button>
          <button type="button" class="btn btn-primary" @click="showUpgrade = false">{{ $t('runners.done') }}</button>
        </div>
      </AppModal>
    </Teleport>

    <ConfirmDialog
      :open="confirmingDelete"
      :title="$t('confirm.title.deleteRunner')"
      :message="runner ? $t('confirm.message.runnerDetail.deleteRunnerNameIts', { name: runner.name }) : ''"
      :confirm-label="$t('action.delete')"
      variant="danger"
      :busy="deleting"
      @confirm="remove"
      @cancel="confirmingDelete = false"
    />
  </div>
</template>

<style scoped>
.page-header { display: flex; align-items: center; justify-content: space-between; gap: 16px; margin-bottom: 20px; }
.header-left { display: flex; align-items: center; gap: 12px; }
.header-title h1 { display: flex; align-items: center; gap: 10px; margin: 0; }
.subline { color: var(--text-secondary); font-size: 13px; }
.header-actions { display: flex; gap: 8px; }
.detail-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 18px 32px; margin: 0; }
.detail-grid dt { color: var(--text-muted); font-size: 12px; text-transform: uppercase; letter-spacing: 0.04em; margin-bottom: 4px; }
.detail-grid dd { margin: 0; font-size: 14px; }
.upgrade-link { margin-left: 8px; padding: 0; border: 0; background: none; color: var(--primary-500); font-size: 12px; font-weight: 500; cursor: pointer; }
.upgrade-link:hover { text-decoration: underline; }
.upgrade-text { font-size: 13px; margin: 0; }
.upgrade-command { margin: 12px 0; white-space: pre-wrap; overflow-wrap: anywhere; }
.detail-wide { grid-column: 1 / -1; }
</style>
