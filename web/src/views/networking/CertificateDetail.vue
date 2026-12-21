<script setup lang="ts">
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { storeToRefs } from 'pinia'
import { useWorkspaceStore } from '@/stores/workspace'
import { useNotificationStore } from '@/stores/notification'
import { certificateApi, type CertificateInput } from '@/api/certificates'
import type { Certificate } from '@/api/types'
import { fmtDate, expiryBadge } from '@/utils/certificate'
import { relativeTime } from '@/utils/time'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import AppModal from '@/components/AppModal.vue'

const route = useRoute()
const router = useRouter()
const ws = useWorkspaceStore()
const { t } = useI18n()
const notify = useNotificationStore()
const { currentWorkspaceId } = storeToRefs(ws)

const certId = computed(() => Number(route.params.id))
const item = ref<Certificate | null>(null)
const usedBy = ref<{ id: number; name: string }[]>([])
const usedByDomains = ref<{ id: number; name: string }[]>([])
const loading = ref(false)

async function load() {
  const wid = currentWorkspaceId.value
  if (!wid || !certId.value) return
  loading.value = true
  try {
    item.value = (await certificateApi.get(wid, certId.value)).data.data
    usedBy.value = (await certificateApi.usage(wid, certId.value)).data.data ?? []
    usedByDomains.value = (await certificateApi.usageDomains(wid, certId.value)).data.data ?? []
  } catch (e) {
    notify.apiError(e)
    router.replace('/certificates')
  } finally {
    loading.value = false
  }
}
watch([certId, currentWorkspaceId], load, { immediate: true })

const managed = computed(() => item.value?.source === 'acme')
const names = computed(() => (item.value?.dns_names?.length ? item.value.dns_names : item.value?.requested_names) ?? [])

// --- Retry / renew (managed certificates) ---
const reissuing = ref(false)
const showRenew = ref(false)
let poll: ReturnType<typeof setTimeout> | null = null
function stopPoll() {
  if (poll) clearTimeout(poll)
  poll = null
}
onBeforeUnmount(stopPoll)

// Issuance runs in the background, so the page follows it until it settles.
function followIssuance() {
  stopPoll()
  poll = setTimeout(async () => {
    poll = null
    const wid = currentWorkspaceId.value
    if (!wid || !item.value) return
    try {
      const cur = (await certificateApi.get(wid, item.value.id)).data.data
      item.value = cur
      if (cur.status === 'issuing') return followIssuance()
      if (cur.status === 'failed') notify.error(t('notify.certificates.issueFailed'), cur.last_error)
      else notify.success(t('notify.certificates.issued'))
    } catch { followIssuance() }
  }, 5000)
}
watch(() => item.value?.status, (st) => { if (st === 'issuing' && !poll) followIssuance() })

async function reissue() {
  const wid = currentWorkspaceId.value
  if (!wid || !item.value) return
  reissuing.value = true
  try {
    item.value = (await certificateApi.reissue(wid, item.value.id)).data.data
    showRenew.value = false
    notify.success(t('notify.certificates.issuanceStarted'))
    followIssuance()
  } catch (e) { notify.apiError(e) }
  finally { reissuing.value = false }
}

// --- Replace (renew) ---
const showReplace = ref(false)
const saving = ref(false)
const form = ref<{ name: string; cert_pem: string; key_pem: string }>({ name: '', cert_pem: '', key_pem: '' })
function openReplace() {
  if (!item.value) return
  form.value = { name: item.value.name, cert_pem: '', key_pem: '' }
  showReplace.value = true
}
async function save() {
  const wid = currentWorkspaceId.value
  if (!wid || !item.value) return
  saving.value = true
  const input: CertificateInput = { name: form.value.name.trim(), cert_pem: form.value.cert_pem, key_pem: form.value.key_pem }
  try {
    await certificateApi.replace(wid, item.value.id, input)
    notify.success(t('notify.certificates.replaced'))
    showReplace.value = false
    load()
  } catch (e) { notify.apiError(e) }
  finally { saving.value = false }
}

// --- Delete ---
const showDelete = ref(false)
const deleting = ref(false)
async function confirmDelete() {
  const wid = currentWorkspaceId.value
  if (!wid || !item.value) return
  deleting.value = true
  try {
    await certificateApi.remove(wid, item.value.id)
    notify.success(t('notify.certificates.deleted'))
    router.replace('/certificates')
  } catch (e) { notify.apiError(e, t('certificates.deleteFailed')) }
  finally { deleting.value = false }
}
</script>

<template>
  <div v-if="item">
    <div class="page-header">
      <div class="title-group">
        <button class="btn-icon btn-icon-muted" :title="$t('certificates.back')" :aria-label="$t('certificates.back')" @click="router.push('/certificates')">
          <span class="mdi mdi-arrow-left"></span>
        </button>
        <div>
          <h1>{{ item.display_name || item.name }}</h1>
          <span class="cell-sub" style="font-family: monospace">{{ item.common_name }}</span>
        </div>
        <span class="badge badge-dot" :class="expiryBadge(item).cls">{{ expiryBadge(item).text }}</span>
      </div>
      <div v-if="ws.canEdit" class="flex items-center gap-2">
        <template v-if="managed">
          <button v-if="item.status === 'failed'" class="btn btn-primary" :disabled="reissuing" @click="reissue"><span class="mdi mdi-refresh"></span>{{ $t('certificates.retry') }}</button>
          <button v-else-if="item.status === 'issuing'" class="btn btn-secondary" disabled><span class="mdi mdi-loading mdi-spin"></span>{{ $t('certificates.issuing') }}</button>
          <button v-else class="btn btn-secondary" :disabled="reissuing" @click="showRenew = true"><span class="mdi mdi-autorenew"></span>{{ $t('certificates.renewNow') }}</button>
        </template>
        <button v-else class="btn btn-secondary" @click="openReplace"><span class="mdi mdi-autorenew"></span>{{ $t('certificates.replaceRenew') }}</button>
        <button class="btn btn-danger" @click="showDelete = true"><span class="mdi mdi-delete-outline"></span>{{ $t('action.delete') }}</button>
      </div>
    </div>

    <div v-if="managed && item.status === 'failed'" class="app-banner app-banner--danger mb-4">
      <span class="mdi mdi-alert-circle-outline app-banner-icon"></span>
      <div class="app-banner-content">
        <p class="app-banner-text">{{ $t('certificates.failedHint') }}<template v-if="item.next_retry_at"> {{ $t('certificates.nextRetry', { when: relativeTime(item.next_retry_at) }) }}</template></p>
        <div v-if="item.last_error" class="code-block" style="margin-top: 8px">{{ item.last_error }}</div>
      </div>
    </div>

    <div class="card mb-4">
      <div class="card-header"><h2>{{ $t('certificates.certificate') }}</h2></div>
      <div class="card-body detail-list">
        <template v-if="managed">
          <div class="detail-row"><span class="detail-key">{{ $t('certificates.source') }}</span><span>{{ $t('certificates.acmeHint') }}</span></div>
          <div class="detail-row">
            <span class="detail-key">{{ $t('certificates.status') }}</span>
            <span v-if="item.status === 'issuing'" class="badge badge-warning"><span class="mdi mdi-loading mdi-spin"></span>{{ $t('certificates.issuing') }}</span>
            <span v-else-if="item.status === 'failed'" class="badge badge-danger">{{ $t('certificates.failed') }}</span>
            <span v-else class="badge badge-success">{{ $t('certificates.active') }}</span>
          </div>
          <div v-if="!item.dns_names?.length" class="detail-row"><span class="detail-key">{{ $t('certificates.requestedNames') }}</span><span class="mono">{{ names.join(', ') || '—' }}</span></div>
        </template>
        <div class="detail-row"><span class="detail-key">{{ $t('certificates.commonName') }}</span><span class="mono">{{ item.common_name || '—' }}</span></div>
        <div class="detail-row"><span class="detail-key">{{ $t('certificates.domainsSan') }}</span><span class="mono">{{ (item.dns_names || []).join(', ') || '—' }}</span></div>
        <div class="detail-row"><span class="detail-key">{{ $t('certificates.issuer') }}</span><span>{{ item.issuer || '—' }}</span></div>
        <div class="detail-row"><span class="detail-key">{{ $t('certificates.serial') }}</span><span class="mono">{{ item.serial_hex || '—' }}</span></div>
        <div class="detail-row"><span class="detail-key">{{ $t('certificates.validFrom') }}</span><span>{{ fmtDate(item.not_before) }}</span></div>
        <div class="detail-row">
          <span class="detail-key">{{ $t('certificates.expires') }}</span>
          <span><span class="badge badge-dot" :class="expiryBadge(item).cls">{{ expiryBadge(item).text }}</span> <span class="text-muted">{{ fmtDate(item.not_after) }}</span></span>
        </div>
        <div class="detail-row"><span class="detail-key">{{ $t('certificates.imported') }}</span><span>{{ fmtDate(item.created_at) }}</span></div>
        <div class="detail-row"><span class="detail-key">{{ $t('planDetail.updated') }}</span><span>{{ fmtDate(item.updated_at) }}</span></div>
      </div>
    </div>

    <div class="card">
      <div class="card-header"><h2>{{ $t('volumes.usedBy') }}</h2></div>
      <div class="card-body">
        <div v-if="usedBy.length || usedByDomains.length" class="used-list">
          <router-link v-for="d in usedByDomains" :key="`d${d.id}`" :to="`/domains/${d.id}`" class="used-row">
            <span class="mdi mdi-web"></span> {{ d.name }} <span class="text-muted">· {{ $t('certificates.usedByDomain') }}</span>
          </router-link>
          <router-link v-for="r in usedBy" :key="r.id" :to="`/routes/${r.id}`" class="used-row">
            <span class="mdi mdi-routes"></span> {{ r.name }}
          </router-link>
        </div>
        <p v-else class="text-muted text-sm" style="margin: 0">{{ $t('certificates.unusedHint') }}</p>
      </div>
    </div>

    <Teleport to="body">
      <AppModal v-if="showReplace" max-width="640px" @close="showReplace = false">
        <div class="modal-header">
          <h3>{{ $t('certificates.replaceCertificate') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="showReplace = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="save">
          <div class="modal-body">
            <div class="form-group">
              <label class="form-label">{{ $t('apps.form.name') }}</label>
              <input v-model="form.name" class="form-input" disabled />
            </div>
            <div class="form-group">
              <label class="form-label">{{ $t('certificates.certPem') }}</label>
              <textarea v-model="form.cert_pem" class="form-input" rows="5" required placeholder="-----BEGIN CERTIFICATE-----" style="font-family: monospace; font-size: 12px"></textarea>
            </div>
            <div class="form-group" style="margin-bottom: 0">
              <label class="form-label">{{ $t('certificates.privateKeyPem') }}</label>
              <textarea v-model="form.key_pem" class="form-input" rows="4" required placeholder="-----BEGIN PRIVATE KEY-----" style="font-family: monospace; font-size: 12px"></textarea>
              <p class="form-hint">{{ $t('certificates.keyHint') }}</p>
            </div>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="showReplace = false">{{ $t('action.cancel') }}</button>
            <button type="submit" class="btn btn-primary" :disabled="saving">{{ saving ? $t('action.saving') : $t('certificates.replace') }}</button>
          </div>
        </form>
      </AppModal>
    </Teleport>

    <ConfirmDialog
      :open="showRenew"
      :title="$t('certificates.renewTitle')"
      :message="$t('certificates.renewConfirm')"
      :confirm-label="$t('certificates.renewNow')"
      variant="primary"
      :busy="reissuing"
      @confirm="reissue"
      @cancel="showRenew = false"
    />
    <ConfirmDialog
      :open="showDelete"
      :title="$t('confirm.title.deleteCertificate')"
      :message="$t('confirm.message.certificateDetail.deleteCertificateNameThis', { name: item.name })"
      :confirm-label="$t('action.delete')"
      variant="danger"
      :busy="deleting"
      @confirm="confirmDelete"
      @cancel="showDelete = false"
    />
  </div>
  <div v-else-if="loading" class="card"><div class="card-body"><span class="spinner"></span></div></div>
</template>

<style scoped>
.title-group { display: flex; align-items: center; gap: 12px; }
.title-group h1 { margin: 0; line-height: 1.2; }
.mono { font-family: monospace; font-size: 13px; }
.text-muted { color: var(--text-muted); }
.form-hint { font-size: 12px; color: var(--text-muted); margin-top: 4px; }
.detail-list { display: flex; flex-direction: column; }
.detail-row { display: flex; justify-content: space-between; align-items: center; gap: 16px; padding: 12px 0; border-bottom: 1px solid var(--border-primary); font-size: 13px; }
.detail-row:last-child { border-bottom: none; }
.detail-key { color: var(--text-muted); }
.used-list { display: flex; flex-direction: column; gap: 6px; }
.used-row { display: inline-flex; align-items: center; gap: 8px; font-size: 13px; color: var(--text-primary); text-decoration: none; }
.used-row:hover { text-decoration: underline; }
</style>
