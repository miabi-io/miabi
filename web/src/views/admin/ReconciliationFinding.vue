<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { adminApi } from '@/api/admin'
import { apiError } from '@/api/client'
import type { ControlManagerFindingDetail, ControlManagerRestoreResult } from '@/api/types'
import { relativeTime } from '@/utils/time'
import { useNotificationStore } from '@/stores/notification'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import AppModal from '@/components/AppModal.vue'
import { ACTION_LABELS, kindLabel, restoreHint, restoreLabel } from './reconciliation'

const route = useRoute()
const notify = useNotificationStore()
const key = computed(() => String(route.params.key))

const finding = ref<ControlManagerFindingDetail | null>(null)
const gone = ref<'resolved' | 'no-sweep' | null>(null)
const loading = ref(false)
const restoring = ref(false)
const confirmStart = ref(false)
const result = ref<ControlManagerRestoreResult | null>(null)
const now = ref(Date.now())

async function load() {
  loading.value = true
  try {
    finding.value = (await adminApi.controlManagerFinding(key.value)).data.data
    gone.value = null
  } catch (err) {
    const code = apiError(err).status
    if (code === 404 || code === 409) {
      finding.value = null
      gone.value = code === 404 ? 'resolved' : 'no-sweep'
    } else {
      notify.apiError(err, 'Failed to load the workload')
    }
  } finally {
    loading.value = false
  }
}

// The sweep runs every minute, so this only has to notice the workload come back.
const POLL_MS = 15000
let poll = 0
let ticker = 0
onMounted(() => {
  load()
  poll = window.setInterval(() => {
    if (!loading.value && !gone.value) load()
  }, POLL_MS)
  ticker = window.setInterval(() => (now.value = Date.now()), 1000)
})
onBeforeUnmount(() => {
  clearInterval(poll)
  clearInterval(ticker)
})

// Stopped from outside Miabi may be deliberate, so starting it asks first.
function onRestore() {
  if (finding.value?.action === 'none') confirmStart.value = true
  else restore()
}

async function restore() {
  restoring.value = true
  try {
    const res = (await adminApi.restoreFindings([key.value])).data.data.results[0]
    result.value = res ?? null
    if (res?.outcome === 'started') notify.success(`${finding.value?.name ?? 'Workload'} is on its way back`)
    else if (res) notify.error(res.reason ?? 'Not restored')
    await load()
  } catch (err) {
    notify.apiError(err, 'Failed to restore')
  } finally {
    restoring.value = false
    confirmStart.value = false
  }
}

const CONDITIONS: Record<string, string> = {
  missing: 'Missing — no longer on its node',
  stopped: 'Stopped outside Miabi',
  start_failed: 'Down — Docker could not reconnect it to its network',
  replaced: 'Replaced by a different volume',
  gone: 'Gone',
}

function exitMeaning(code: number): string {
  if (code === 0) return 'clean exit: stopped with docker stop, or the process ended'
  if (code === 137) return 'killed: docker kill, or out of memory'
  if (code === 143) return 'terminated by a signal'
  return 'the process exited with an error'
}

function when(ts?: string): string {
  if (!ts) return '—'
  return `${new Date(ts).toLocaleString()} (${relativeTime(ts, now.value)})`
}

// Mirrors the server's cooldown so the button says why it is off instead of failing.
const NOTIFY_COOLDOWN_MS = 10 * 60 * 1000
const MAX_NOTE = 500
const showNotify = ref(false)
const note = ref('')
const notifying = ref(false)
const notifyWaitMs = computed(() => {
  const at = finding.value?.notified_at
  return at ? Math.max(0, new Date(at).getTime() + NOTIFY_COOLDOWN_MS - now.value) : 0
})

async function sendNotify() {
  notifying.value = true
  try {
    await adminApi.notifyFindingWorkspace(key.value, note.value.trim())
    notify.success('The workspace owner and admins were notified')
    showNotify.value = false
    note.value = ''
    await load()
  } catch (err) {
    notify.apiError(err, 'Failed to notify the workspace')
  } finally {
    notifying.value = false
  }
}

const HISTORY_LABELS: Record<string, string> = {
  restore: 'Redeployed',
  start: 'Started again',
  breaker_open: 'Automatic restore gave up',
  notify: 'Workspace notified',
}

const resultText = computed(() => {
  const r = result.value
  if (!r) return ''
  if (r.outcome !== 'started') return r.reason ?? r.outcome
  if (r.action === 'start') return 'Started. It leaves this report at the next check once it stays up.'
  if (r.action === 'gateway_ensure') return 'Gateway recreated.'
  return `Redeploy${r.deployment_id ? ` #${r.deployment_id}` : ''} queued. It leaves this report once it is running.`
})
</script>

<template>
  <div>
    <div class="page-header">
      <div>
        <router-link :to="{ name: 'admin-reconciliation' }" class="back-link">
          <span class="mdi mdi-arrow-left"></span> Reconciliation
        </router-link>
        <h1>{{ finding?.name ?? 'Missing workload' }}</h1>
        <p v-if="finding" class="page-subtitle">{{ kindLabel(finding) }}</p>
      </div>
      <div v-if="finding && finding.kind !== 'volume'" class="header-actions">
        <button
          class="btn btn-primary"
          :disabled="!finding.restorable || restoring"
          :title="finding.refused_reason ?? ''"
          @click="onRestore"
        >
          <span class="mdi" :class="restoring ? 'mdi-loading mdi-spin' : 'mdi-backup-restore'"></span>
          {{ restoreLabel(finding) }}
        </button>
      </div>
    </div>

    <div v-if="loading && !finding && !gone" class="card">
      <div class="card-body" style="display: flex; justify-content: center; padding: 48px 0"><span class="spinner"></span></div>
    </div>

    <div v-else-if="gone" class="card">
      <div class="empty-state">
        <span class="mdi mdi-check-circle-outline" style="font-size: 44px; color: var(--success-600)" v-if="gone === 'resolved'"></span>
        <span class="mdi mdi-cloud-off-outline" style="font-size: 44px; color: var(--text-muted)" v-else></span>
        <h3>{{ gone === 'resolved' ? 'No longer missing' : 'No check has run here' }}</h3>
        <p class="text-muted">
          <template v-if="gone === 'resolved'">It is running again, or Miabi no longer expects it to run.</template>
          <template v-else>This control plane is standing by or has just started, so it holds no findings yet.</template>
        </p>
        <router-link class="btn btn-secondary mt-4" :to="{ name: 'admin-reconciliation' }">Back to Reconciliation</router-link>
      </div>
    </div>

    <template v-else-if="finding">
      <div v-if="result" class="notice mb-4" :class="result.outcome === 'started' ? 'notice-ok' : 'notice-bad'">
        {{ resultText }}
      </div>
      <div v-else-if="!finding.restorable && finding.refused_reason && finding.kind !== 'volume'" class="notice notice-bad mb-4">
        Cannot be restored from here: {{ finding.refused_reason }}
      </div>

      <div class="card mb-4">
        <div class="card-header"><h2>What happened</h2></div>
        <div class="card-body">
          <div class="kv">
            <span class="kv-label">Condition</span>
            <span class="kv-value">{{ CONDITIONS[finding.class] ?? finding.class }}</span>
          </div>
          <div v-if="finding.stopped_at" class="kv">
            <span class="kv-label">Stopped</span>
            <span class="kv-value">{{ when(finding.stopped_at) }}</span>
          </div>
          <div v-if="finding.exit_code !== undefined" class="kv">
            <span class="kv-label">Exit code</span>
            <span class="kv-value"><span class="mono">{{ finding.exit_code }}</span> — {{ exitMeaning(finding.exit_code) }}</span>
          </div>
          <div class="kv">
            <span class="kv-label">Noticed</span>
            <span class="kv-value">
              {{ when(finding.first_seen_at) }}
              <span v-if="finding.trigger === 'event'" class="text-muted"> · caught by a container event</span>
            </span>
          </div>
          <div class="kv">
            <span class="kv-label">Last checked</span>
            <span class="kv-value">{{ when(finding.last_seen_at) }}</span>
          </div>
          <div class="kv">
            <span class="kv-label">Recommended</span>
            <span class="kv-value">
              {{ ACTION_LABELS[finding.action] ?? finding.action }}
              <span v-if="finding.action === 'none' && finding.class === 'stopped'" class="text-muted">
                — it may have been stopped on purpose; start it only if it should run
              </span>
            </span>
          </div>
          <div v-if="finding.kind === 'volume'" class="kv">
            <span class="kv-label">Restore</span>
            <span class="kv-value" :class="{ 'text-danger': finding.restore && !finding.restore.available }">
              {{ restoreHint(finding, now) || '—' }}
            </span>
          </div>
          <div v-if="finding.attempts" class="kv">
            <span class="kv-label">Attempts</span>
            <span class="kv-value">
              {{ finding.attempts }}
              <span v-if="finding.breaker_open" class="text-danger"> · gave up — needs a look</span>
            </span>
          </div>
          <div v-if="finding.blocked_reason" class="kv">
            <span class="kv-label">Blocked</span>
            <span class="kv-value text-danger">{{ finding.blocked_reason }}</span>
          </div>
        </div>
      </div>

      <div class="grid-2">
        <div class="card">
          <div class="card-header"><h2>Workspace</h2></div>
          <div v-if="finding.workspace" class="card-body">
            <div class="kv">
              <span class="kv-label">Name</span>
              <span class="kv-value">
                {{ finding.workspace.display_name || finding.workspace.name }}
                <span class="mono text-muted"> {{ finding.workspace.name }}</span>
              </span>
            </div>
            <div class="kv">
              <span class="kv-label">Owner</span>
              <span class="kv-value">{{ finding.workspace.owner_name || '—' }}</span>
            </div>
            <div class="ws-actions mt-4">
              <router-link class="btn btn-secondary btn-sm" :to="`/admin/workspaces/${finding.workspace.id}`">
                Open workspace
              </router-link>
              <button
                class="btn btn-secondary btn-sm"
                :disabled="notifyWaitMs > 0"
                :title="notifyWaitMs > 0 ? `Already notified; wait ${Math.ceil(notifyWaitMs / 60000)} min to send again` : ''"
                @click="showNotify = true"
              >
                <span class="mdi mdi-bell-ring-outline"></span> Notify workspace
              </button>
            </div>
            <p v-if="finding.notified_at" class="cell-sub notified">Notified {{ relativeTime(finding.notified_at, now) }}</p>
          </div>
          <div v-else class="card-body text-muted">Not part of a workspace: this is platform infrastructure.</div>
        </div>

        <div class="card">
          <div class="card-header"><h2>Location</h2></div>
          <div class="card-body">
            <div v-if="finding.cluster" class="kv">
              <span class="kv-label">Cluster</span>
              <router-link class="kv-value" :to="`/admin/clusters/${finding.cluster.id}`">{{ finding.cluster.name }}</router-link>
            </div>
            <div v-else-if="finding.node" class="kv">
              <span class="kv-label">Node</span>
              <router-link class="kv-value" :to="`/admin/nodes/${finding.node.id}`">{{ finding.node.name }}</router-link>
            </div>
            <div v-else class="text-muted">Local node</div>
          </div>
        </div>
      </div>

      <div class="card mt-4">
        <div class="card-header">
          <h2>Platform actions</h2>
          <span class="text-muted">by the control manager and platform admins</span>
        </div>
        <div v-if="!finding.history.length" class="card-body text-muted">Nothing done about it yet.</div>
        <div v-else class="table-wrapper">
          <table>
            <thead><tr><th>When</th><th>What</th><th>Who</th><th>Detail</th></tr></thead>
            <tbody>
              <tr v-for="(h, i) in finding.history" :key="i">
                <td class="cell-sub" :title="new Date(h.at).toLocaleString()">{{ relativeTime(h.at, now) }}</td>
                <td :class="{ 'text-danger': h.action === 'breaker_open' }">{{ HISTORY_LABELS[h.action] ?? h.action }}</td>
                <td class="cell-sub">{{ h.actor }}</td>
                <td class="cell-sub detail">{{ h.detail || '—' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <AppModal v-if="showNotify" @close="showNotify = false">
        <div class="modal-header">
          <h3>Notify {{ finding.workspace?.display_name || finding.workspace?.name }}</h3>
          <button class="btn-icon btn-icon-muted" aria-label="Close" @click="showNotify = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="sendNotify">
          <div class="modal-body">
            <p class="text-muted" style="font-size: 13px; margin-bottom: 12px">
              The workspace's owner and admins get an inbox message saying {{ finding.name }} is not running, when it
              stopped, and a link to it. Nothing else about the workload is shared.
            </p>
            <label class="form-label">Message <span class="text-muted">(optional)</span></label>
            <textarea
              v-model="note"
              class="form-input"
              rows="4"
              :maxlength="MAX_NOTE"
              placeholder="e.g. Was this stopped on purpose? Reply to platform support if it should be running."
            ></textarea>
            <p class="form-hint">{{ note.length }}/{{ MAX_NOTE }}</p>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showNotify = false">Cancel</button>
            <button type="submit" class="btn btn-primary" :disabled="notifying">{{ notifying ? 'Sending…' : 'Send' }}</button>
          </div>
        </form>
      </AppModal>

      <ConfirmDialog
        :open="confirmStart"
        :title="`Start ${finding.name}?`"
        message="It was stopped outside Miabi, possibly on purpose by the workspace's owner or an operator. Start it only if it should be running."
        confirm-label="Start it"
        :busy="restoring"
        @confirm="restore"
        @cancel="confirmStart = false"
      />
    </template>
  </div>
</template>

<style scoped>
.page-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
}
.page-subtitle {
  margin: 4px 0 0;
  font-size: 13px;
  color: var(--text-muted);
}
.header-actions {
  flex-shrink: 0;
}
.back-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--text-muted);
  font-size: 13px;
  text-decoration: none;
  margin-bottom: 4px;
}
.back-link:hover {
  color: var(--text);
}
.kv {
  display: flex;
  gap: 12px;
  padding: 8px 0;
  border-top: 1px solid var(--border-primary);
  font-size: 13px;
}
.kv:first-child {
  border-top: none;
}
.kv-label {
  width: 110px;
  flex-shrink: 0;
  font-size: 12px;
  font-weight: 600;
  color: var(--text-muted);
  text-transform: uppercase;
}
.notified {
  margin: 8px 0 0;
}
.ws-actions {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}
.detail {
  max-width: 360px;
  white-space: normal;
}
.grid-2 {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(300px, 1fr));
  gap: 16px;
}
.notice {
  padding: 10px 14px;
  border-radius: 8px;
  font-size: 13px;
  border: 1px solid var(--border-primary);
}
.notice-ok {
  border-color: var(--success-600);
  color: var(--success-600);
}
.notice-bad {
  border-color: var(--danger-600);
  color: var(--danger-600);
}
</style>
