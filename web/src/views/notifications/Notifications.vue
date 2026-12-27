<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { ref, watch } from 'vue'
import { storeToRefs } from 'pinia'
import { useWorkspaceStore } from '@/stores/workspace'
import { useNotificationStore } from '@/stores/notification'
import { channelApi, type ChannelInput } from '@/api/notifications'
import { NOTIFIABLE_EVENT_GROUPS, eventLabel, groupLabel } from '@/constants/notifiableEvents'
import type { NotificationChannel } from '@/api/types'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import AppModal from '@/components/AppModal.vue'

const ws = useWorkspaceStore()
const { t } = useI18n()
const notify = useNotificationStore()
const { currentWorkspaceId } = storeToRefs(ws)

const items = ref<NotificationChannel[]>([])
const loading = ref(false)
const testing = ref<number | null>(null)

const showModal = ref(false)
const saving = ref(false)
const editing = ref<NotificationChannel | null>(null)
const form = ref<ChannelInput>({ type: 'telegram', name: '', bot_token: '', chat_id: '', webhook_url: '', events: [], enabled: true })

const channelTypes: { value: 'telegram' | 'slack' | 'discord'; label: string }[] = [
  { value: 'telegram', label: 'Telegram' },
  { value: 'slack', label: 'Slack' },
  { value: 'discord', label: 'Discord' },
]
function typeLabel(t: string) {
  return channelTypes.find((c) => c.value === t)?.label ?? t
}

async function load(id: number | null) {
  if (!id) {
    items.value = []
    return
  }
  loading.value = true
  try {
    items.value = (await channelApi.list(id)).data.data ?? []
  } catch (e) {
    notify.apiError(e)
  } finally {
    loading.value = false
  }
}
watch(currentWorkspaceId, load, { immediate: true })

function openCreate() {
  editing.value = null
  form.value = { type: 'telegram', name: '', bot_token: '', chat_id: '', webhook_url: '', events: [], enabled: true }
  showModal.value = true
}
function openEdit(c: NotificationChannel) {
  editing.value = c
  form.value = {
    type: c.type,
    name: c.name,
    bot_token: '',
    chat_id: c.config?.chat_id ?? '',
    webhook_url: '',
    events: [...c.events],
    enabled: c.enabled,
  }
  showModal.value = true
}

function toggleEvent(value: string) {
  const set = new Set(form.value.events)
  set.has(value) ? set.delete(value) : set.add(value)
  form.value.events = [...set]
}

async function save() {
  if (!currentWorkspaceId.value) return
  if (form.value.events.length === 0) {
    notify.error(t('notify.common.selectAtLeastOneEvent'))
    return
  }
  saving.value = true
  try {
    if (editing.value) {
      await channelApi.update(currentWorkspaceId.value, editing.value.id, form.value)
      notify.success(t('notify.notifications.channelUpdated'))
    } else {
      await channelApi.create(currentWorkspaceId.value, form.value)
      notify.success(t('notify.notifications.channelAdded'))
    }
    showModal.value = false
    load(currentWorkspaceId.value)
  } catch (e) {
    notify.apiError(e)
  } finally {
    saving.value = false
  }
}

async function test(c: NotificationChannel) {
  if (!currentWorkspaceId.value) return
  testing.value = c.id
  try {
    await channelApi.test(currentWorkspaceId.value, c.id)
    notify.success(t('notify.notifications.testSent', { name: c.name }))
  } catch (e) {
    notify.apiError(e, t('notify.notifications.testFailed'))
  } finally {
    testing.value = null
  }
}

const pendingDelete = ref<NotificationChannel | null>(null)
const deleting = ref(false)
async function confirmDelete() {
  if (!currentWorkspaceId.value || !pendingDelete.value) return
  deleting.value = true
  try {
    await channelApi.remove(currentWorkspaceId.value, pendingDelete.value.id)
    notify.success(t('notify.notifications.channelDeleted'))
    pendingDelete.value = null
    load(currentWorkspaceId.value)
  } catch (e) {
    notify.apiError(e)
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <div>
    <div class="page-header">
      <p class="subtitle">{{ $t('notifications.subtitle') }}</p>
      <button v-if="ws.isWorkspaceAdmin" class="btn btn-primary" @click="openCreate">
        <span class="mdi mdi-plus"></span>{{ $t('notifications.newChannel') }}</button>
    </div>

    <div class="card">
      <div v-if="loading && items.length === 0" class="card-body"><span class="spinner"></span></div>
      <div v-else-if="items.length === 0" class="empty-state">
        <span class="mdi mdi-send-outline" style="font-size: 44px; color: var(--text-muted)"></span>
        <h3>{{ $t('notifications.noChannels') }}</h3>
        <p>{{ $t('notifications.telegramHint') }}</p>
        <button v-if="ws.isWorkspaceAdmin" class="btn btn-primary mt-4" @click="openCreate">{{ $t('notifications.addAChannel') }}</button>
      </div>
      <div v-else class="table-wrapper">
        <table>
          <thead><tr><th>{{ $t('notifications.channel') }}</th><th>{{ $t('notifications.chat') }}</th><th>{{ $t('notifications.events') }}</th><th>{{ $t('dashboard.col.status') }}</th><th></th></tr></thead>
          <tbody>
            <tr v-for="c in items" :key="c.id">
              <td>
                <div class="cell-id">
                  <span class="avatar avatar-sm"><span class="mdi mdi-send" style="font-size: 14px"></span></span>
                  <span class="cell-text">
                    <span class="cell-title">{{ c.name }}</span>
                    <span class="cell-sub">{{ typeLabel(c.type) }}</span>
                  </span>
                </div>
              </td>
              <td class="cell-sub">{{ c.config?.chat_id || '—' }}</td>
              <td class="cell-sub">{{ $t('count.events', c.events.length) }}</td>
              <td>
                <span class="badge" :class="c.enabled ? 'badge-success' : 'badge-neutral'">
                  {{ c.enabled ? $t('notifications.status.enabled') : $t('notifications.status.disabled') }}
                </span>
              </td>
              <td class="text-right table-actions">
                <button v-if="ws.isWorkspaceAdmin" class="btn-icon btn-icon-muted" :title="$t('webhooks.sendTest')" :aria-label="$t('webhooks.sendTest')" :disabled="testing === c.id" @click="test(c)">
                  <span class="mdi" :class="testing === c.id ? 'mdi-loading mdi-spin' : 'mdi-send-outline'"></span>
                </button>
                <button v-if="ws.isWorkspaceAdmin" class="btn-icon btn-icon-muted" :title="$t('action.edit')" :aria-label="$t('action.edit')" @click="openEdit(c)"><span class="mdi mdi-pencil-outline"></span></button>
                <button v-if="ws.isWorkspaceAdmin" class="btn-icon btn-icon-danger" :title="$t('action.delete')" :aria-label="$t('action.delete')" @click="pendingDelete = c"><span class="mdi mdi-delete-outline"></span></button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <Teleport to="body">
      <AppModal v-if="showModal" @close="showModal = false">
        <div class="modal-header">
          <h3>{{ editing ? $t('notifications.editChannel') : $t('notifications.newChannelTitle') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="showModal = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="save">
          <div class="modal-body">
            <div class="form-group">
              <label class="form-label">{{ $t('notifications.type') }}</label>
              <select v-model="form.type" class="form-select" :disabled="!!editing" :aria-label="$t('notifications.type')">
                <option v-for="t in channelTypes" :key="t.value" :value="t.value">{{ t.label }}</option>
              </select>
            </div>
            <div class="form-group">
              <label class="form-label">{{ $t('apps.form.name') }}</label>
              <input v-model="form.name" class="form-input" :placeholder="$t('notifications.namePlaceholder')" :aria-label="$t('apps.form.name')" required autofocus />
            </div>

            <!-- Telegram -->
            <template v-if="form.type === 'telegram'">
              <div class="form-group">
                <label class="form-label">{{ $t('notifications.botToken') }} <span v-if="editing" class="text-muted">{{ $t('secrets.keepCurrent') }}</span></label>
                <input v-model="form.bot_token" type="password" class="form-input" placeholder="123456:ABC-DEF…" autocomplete="new-password" :aria-label="$t('notifications.botToken')" :required="!editing" />
                <i18n-t keypath="notifications.botFatherHint" tag="p" class="form-hint"><template #bot><strong>@BotFather</strong></template></i18n-t>
              </div>
              <div class="form-group">
                <label class="form-label">{{ $t('notifications.chatId') }}</label>
                <input v-model="form.chat_id" class="form-input" placeholder="e.g. -1001234567890" :aria-label="$t('notifications.chatId')" required />
                <p class="form-hint">{{ $t('notifications.chatIdHint') }}</p>
              </div>
            </template>

            <!-- Slack / Discord -->
            <template v-else>
              <div class="form-group">
                <label class="form-label">{{ $t('notifications.webhookUrl') }} <span v-if="editing" class="text-muted">{{ $t('secrets.keepCurrent') }}</span></label>
                <input v-model="form.webhook_url" type="password" class="form-input" :placeholder="form.type === 'slack' ? 'https://hooks.slack.com/services/…' : 'https://discord.com/api/webhooks/…'" autocomplete="new-password" :aria-label="$t('notifications.webhookUrl')" :required="!editing" />
                <p class="form-hint">{{ $t('notifications.incomingWebhookHint', { service: typeLabel(form.type || '') }) }}</p>
              </div>
            </template>
            <div class="form-group">
              <label class="form-label">{{ $t('notifications.events') }}</label>
              <div v-for="g in NOTIFIABLE_EVENT_GROUPS" :key="g.label" class="event-group">
                <div class="event-group-label">{{ groupLabel(g) }}</div>
                <div class="event-grid">
                  <label v-for="e in g.events" :key="e.value" class="event-option">
                    <input type="checkbox" :checked="form.events.includes(e.value)" @change="toggleEvent(e.value)" />
                    <span>{{ eventLabel(e.value) }}</span>
                  </label>
                </div>
              </div>
            </div>
            <div class="form-group" style="margin-bottom: 0">
              <label class="check-row">
                <input type="checkbox" v-model="form.enabled" />
                <span>{{ $t('jobs.enabled') }}</span>
              </label>
            </div>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showModal = false">{{ $t('action.cancel') }}</button>
            <button type="submit" class="btn btn-primary" :disabled="saving">
              {{ saving ? $t('action.saving') : editing ? $t('action.save') : $t('notifications.addChannel') }}
            </button>
          </div>
        </form>
      </AppModal>
    </Teleport>

    <ConfirmDialog
      :open="!!pendingDelete"
      :title="$t('confirm.title.deleteChannel')"
      :message="$t('confirm.message.notifications.deleteNotificationChannelName', { name: pendingDelete?.name })"
      :confirm-label="$t('action.delete')"
      variant="danger"
      :busy="deleting"
      @confirm="confirmDelete"
      @cancel="pendingDelete = null"
    />
  </div>
</template>

<style scoped>
.section-head { display: flex; align-items: center; justify-content: space-between; gap: 16px; margin-bottom: 16px; }
.subtitle { font-size: 13px; color: var(--text-muted); margin: 0; }
.text-muted { color: var(--text-muted); font-weight: 400; }
.mdi-spin { animation: spin 0.8s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
.event-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 8px 16px; }
.event-option, .check-row { display: flex; align-items: center; gap: 8px; font-size: 13px; cursor: pointer; }
.event-option input, .check-row input { width: 15px; height: 15px; }

.event-group + .event-group {
  margin-top: 12px;
}
.event-group-label {
  margin-bottom: 6px;
  color: var(--text-muted);
  font-size: 12px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.04em;
}
</style>
