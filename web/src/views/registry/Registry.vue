<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  registryApi,
  type RegistryInfo,
  type RegistryRepository,
  type RegistryUsage,
  type RetentionOverride,
  type RetentionPolicy,
  type RetentionWorkspaceReport,
} from '@/api/registry'
import { useWorkspaceStore } from '@/stores/workspace'
import { useNotificationStore } from '@/stores/notification'
import { usePagination } from '@/composables/usePagination'
import Pagination from '@/components/Pagination.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import { copyText } from '@/utils/clipboard'
import { formatBytes } from '@/utils/bytes'
import { relativeTime } from '@/utils/time'

const route = useRoute()
const { t } = useI18n()
const router = useRouter()
const ws = useWorkspaceStore()
const notify = useNotificationStore()

type Tab = 'repositories' | 'connect'
const tabs: { id: Tab; label: string; icon: string }[] = [
  { id: 'repositories', label: 'registry.repositories', icon: 'mdi-cube-outline' },
  { id: 'connect', label: 'registry.connect', icon: 'mdi-console-line' },
]
const activeTab = computed<Tab>(() => (route.query.tab as Tab) || 'repositories')
function setTab(t: Tab) {
  router.replace({ query: { ...route.query, tab: t } })
}

const wsId = computed(() => ws.currentWorkspaceId)

const info = ref<RegistryInfo | null>(null)
const repos = ref<RegistryRepository[]>([])
const loading = ref(true)
const reposLoading = ref(false)

// Tag search belongs on the repository page; filtering here would read every tag of every repository.
const search = ref('')
let searchTimer: ReturnType<typeof setTimeout> | undefined

function onSearch() {
  // Each keystroke would otherwise walk the registry catalog.
  clearTimeout(searchTimer)
  searchTimer = setTimeout(() => goToPage(0), 250)
}

function openRepo(name: string) {
  router.push({ name: 'registry-image', params: { repo: name } })
}

/** A repository whose last tag was deleted stays in the catalog with an empty tag list until GC. */
function preview(r: RegistryRepository): string[] {
  return r.tags ?? []
}

const usage = ref<RegistryUsage | null>(null)
const usageByRepo = computed(() => new Map((usage.value?.repositories ?? []).map((r) => [r.name, r])))
const usagePercent = computed(() =>
  usage.value && usage.value.quota_bytes > 0 ? Math.min(100, (usage.value.total_bytes / usage.value.quota_bytes) * 100) : 0,
)
const usedText = computed(() => (usage.value?.total_bytes ? formatBytes(usage.value.total_bytes) : '0 B'))
const usageBarClass = computed(() => (usagePercent.value >= 95 ? 'bar-danger' : usagePercent.value >= 80 ? 'bar-warning' : ''))
const quotaSourceText = computed(() => {
  const u = usage.value
  if (!u || u.quota_bytes <= 0) return ''
  if (u.quota_source === 'plan') return t('registry.quotaFromPlan', { plan: u.quota_plan })
  if (u.quota_source === 'override') return t('registry.quotaFromWorkspace')
  return ''
})
const quotaState = computed<'reached' | 'near' | ''>(() => {
  const u = usage.value
  if (!u || u.quota_bytes <= 0) return ''
  if (u.total_bytes >= u.quota_bytes) return 'reached'
  return usagePercent.value >= 80 ? 'near' : ''
})

const canFreeSpace = computed(() => ws.isWorkspaceAdmin && !!info.value?.delete_enabled && !!retention.value && quotaState.value !== '')
const freeSpace = ref<RetentionWorkspaceReport | null>(null)
const freeSpaceBusy = ref(false)
async function previewFreeSpace() {
  if (!wsId.value) return
  freeSpaceBusy.value = true
  try {
    freeSpace.value = (await registryApi.runWorkspaceRetention(wsId.value, true)).data.data
  } catch (e) {
    notify.apiError(e)
  } finally {
    freeSpaceBusy.value = false
  }
}
async function confirmFreeSpace() {
  if (!wsId.value || !freeSpace.value?.count) return
  freeSpaceBusy.value = true
  try {
    const rep = (await registryApi.runWorkspaceRetention(wsId.value, false)).data.data
    freeSpace.value = null
    notify.success(t('registry.freeSpaceDone', { n: rep.count }))
    loadUsage()
    goToPage(pageable.value.current_page)
  } catch (e) {
    notify.apiError(e)
  } finally {
    freeSpaceBusy.value = false
  }
}

// The first read walks the registry, so it never blocks the repository list.
let usageRetry: ReturnType<typeof setTimeout> | undefined
async function loadUsage(attempt = 0) {
  clearTimeout(usageRetry)
  if (!wsId.value || !info.value?.enabled) return
  try {
    usage.value = (await registryApi.usage(wsId.value)).data.data
    // A push or delete is being recounted; look again shortly rather than show the old number as current.
    if (usage.value.stale && attempt < 10) usageRetry = setTimeout(() => loadUsage(attempt + 1), 3000)
  } catch {
    usage.value = null
  }
}
onBeforeUnmount(() => clearTimeout(usageRetry))

const retention = ref<{ platform: RetentionPolicy; override: RetentionOverride } | null>(null)
type RetentionMode = 'follow' | 'more' | 'off'
const retentionMode = ref<RetentionMode>('follow')
const retentionKeep = ref(10)
const savingRetention = ref(false)
const retentionChanged = computed(() => {
  const o = retention.value?.override
  if (!o) return false
  const mode: RetentionMode = o.disabled ? 'off' : o.keep_images > 0 ? 'more' : 'follow'
  return mode !== retentionMode.value || (mode === 'more' && o.keep_images !== retentionKeep.value)
})

async function loadRetention() {
  if (!wsId.value) return
  try {
    retention.value = (await registryApi.workspaceRetention(wsId.value)).data.data
    const o = retention.value.override
    retentionMode.value = o.disabled ? 'off' : o.keep_images > 0 ? 'more' : 'follow'
    retentionKeep.value = o.keep_images > 0 ? o.keep_images : Math.max(10, retention.value.platform.keep_images * 2)
  } catch {
    retention.value = null
  }
}

async function saveRetention() {
  if (!wsId.value || !retention.value) return
  savingRetention.value = true
  try {
    retention.value.override = (await registryApi.saveWorkspaceRetention(wsId.value, {
      disabled: retentionMode.value === 'off',
      keep_images: retentionMode.value === 'more' ? retentionKeep.value : 0,
    })).data.data
    notify.success(t('registry.retentionSaved'))
  } catch (e) {
    notify.apiError(e)
  } finally {
    savingRetention.value = false
  }
}

async function loadInfo() {
  if (!wsId.value) return
  try {
    info.value = (await registryApi.info(wsId.value)).data.data
  } catch (e) {
    notify.apiError(e)
  }
}

const { pageable, goToPage } = usePagination(async (page) => {
  if (!wsId.value) {
    repos.value = []
    return
  }
  // The pager may fire before the info call lands.
  if (!info.value) await loadInfo()
  loading.value = false
  if (!info.value?.enabled) {
    repos.value = []
    return
  }
  reposLoading.value = true
  loadUsage()
  if (!retention.value) loadRetention()
  try {
    const res = await registryApi.repositories(wsId.value, page, pageable.value.size, search.value.trim())
    repos.value = res.data.data ?? []
    pageable.value = res.data.pageable
  } catch (e) {
    notify.apiError(e)
  } finally {
    reposLoading.value = false
  }
})

async function copy(text: string) {
  if (await copyText(text)) notify.success(t('notify.common.copiedToClipboard'))
  else notify.error(t('notify.common.copyFailedSelectAndCopy'))
}

watch(wsId, async () => {
  loading.value = true
  search.value = '' // a filter from the previous workspace means nothing here
  info.value = null
  usage.value = null
  retention.value = null
  await loadInfo()
  loading.value = false
  await goToPage(0)
})
</script>

<template>
  <div>
    <div class="page-header">
      <h1>{{ $t('adminNav.infrastructure.containerRegistry') }}</h1>
      <code v-if="info?.enabled" class="host-pill mono">{{ info.host }}</code>
    </div>

    <div v-if="loading" class="card"><div class="card-body"><span class="spinner"></span></div></div>

    <!-- Registry disabled platform-wide -->
    <div v-else-if="info && !info.enabled" class="card">
      <div class="card-body empty">
        <span class="mdi mdi-cube-off-outline empty-icon"></span>
        <div>
          <p class="empty-title">{{ $t('registry.disabledTitle') }}</p>
          <i18n-t keypath="registry.disabledHint" tag="p" class="text-muted text-sm"><template #menu><strong>{{ $t('nav.palette.adminSub') }} → {{ $t('adminNav.infrastructure.containerRegistry') }}</strong></template></i18n-t>
        </div>
      </div>
    </div>

    <template v-else-if="info">
      <div class="tabs">
        <button v-for="t in tabs" :key="t.id" class="tab" :class="{ active: activeTab === t.id }" @click="setTab(t.id)">
          <span class="mdi" :class="t.icon"></span> {{ $t(t.label) }}
        </button>
      </div>

      <!-- Repositories -->
      <template v-if="activeTab === 'repositories'">
        <div v-if="usage" class="card mb-4">
          <div class="card-body usage">
            <div class="usage-head">
              <span class="usage-label">{{ $t('registry.usage') }}</span>
              <span class="usage-value">
                {{ usage.quota_bytes > 0
                  ? $t('registry.usageOfQuota', { used: usedText, quota: formatBytes(usage.quota_bytes) })
                  : $t('registry.usageNoQuota', { used: usedText }) }}
              </span>
              <span class="text-muted text-sm usage-when">
                {{ usage.stale ? $t('registry.usageRefreshing') : usage.computed_at ? $t('registry.usageUpdated', { when: relativeTime(usage.computed_at) }) : '' }}
              </span>
            </div>
            <div v-if="usage.quota_bytes > 0" class="usage-bar" role="progressbar" :aria-valuenow="Math.round(usagePercent)" aria-valuemin="0" aria-valuemax="100">
              <div class="usage-fill" :class="usageBarClass" :style="{ width: `${usagePercent}%` }"></div>
            </div>
            <p v-if="quotaSourceText" class="text-muted text-sm usage-source">{{ quotaSourceText }}</p>
            <p v-if="usage.push_disabled" class="text-sm quota-note text-warning">
              <span class="mdi mdi-upload-off-outline"></span>
              {{ usage.quota_source === 'plan' ? $t('registry.pushDisabledPlan', { plan: usage.quota_plan }) : $t('registry.pushDisabledWorkspace') }}
            </p>
            <div v-else-if="quotaState" class="quota-note" :class="quotaState === 'reached' ? 'text-danger' : 'text-warning'">
              <p class="text-sm">
                <span class="mdi mdi-alert-outline"></span>
                {{ quotaState === 'reached' ? $t('registry.quotaReached') : $t('registry.quotaNear') }}
              </p>
              <button v-if="canFreeSpace" class="btn btn-secondary btn-sm" :disabled="freeSpaceBusy" @click="previewFreeSpace">
                <span class="mdi mdi-broom" :class="{ 'mdi-spin': freeSpaceBusy && !freeSpace }"></span>{{ $t('registry.freeSpace') }}</button>
            </div>
            <p class="text-muted text-sm usage-hint">{{ $t('registry.usageReclaimHint') }}</p>
            <div v-if="retention?.platform.enabled" class="retention">
              <p class="text-sm">
                <span class="mdi mdi-history"></span>
                <template v-if="retention.override.disabled">{{ $t('registry.retentionOptedOut') }}</template>
                <template v-else>{{ $t('registry.retentionRule', {
                  n: Math.max(retention.platform.keep_images, retention.override.keep_images),
                  days: retention.platform.min_age_days,
                }) }}</template>
              </p>
              <div v-if="ws.isWorkspaceAdmin" class="retention-form">
                <select v-model="retentionMode" class="form-select" :aria-label="$t('registry.retentionChoice')">
                  <option value="follow">{{ $t('registry.retentionFollow', { n: retention.platform.keep_images }) }}</option>
                  <option value="more">{{ $t('registry.retentionMore') }}</option>
                  <option value="off">{{ $t('registry.retentionOff') }}</option>
                </select>
                <input
                  v-if="retentionMode === 'more'"
                  v-model.number="retentionKeep"
                  type="number"
                  :min="retention.platform.keep_images + 1"
                  class="form-input retention-keep"
                  :aria-label="$t('registry.retentionKeepLabel')"
                />
                <button class="btn btn-secondary btn-sm" :disabled="!retentionChanged || savingRetention" @click="saveRetention">
                  {{ $t('action.save') }}</button>
              </div>
            </div>
          </div>
        </div>

        <div class="card">
          <div class="card-header repos-header">
            <div>
              <h2>{{ $t('registry.repositories') }}</h2>
              <p class="text-muted text-sm" style="margin: 2px 0 0">
                {{ search ? $t('registry.repoCountMatching', pageable.total_elements) : $t('registry.repoCount', pageable.total_elements) }}
              </p>
            </div>
            <div class="repos-actions">
              <div class="search">
                <span class="mdi mdi-magnify"></span>
                <input v-model="search" class="form-input" type="search" :placeholder="$t('registry.filterImages')" :aria-label="$t('registry.filterImages')" @input="onSearch" />
              </div>
              <button class="btn btn-secondary btn-sm" :disabled="reposLoading" @click="goToPage(pageable.current_page)">
                <span class="mdi mdi-refresh" :class="{ 'mdi-spin': reposLoading }"></span>{{ $t('volumes.refresh') }}</button>
            </div>
          </div>

          <div v-if="reposLoading && repos.length === 0" class="card-body"><span class="spinner"></span></div>

          <div v-else-if="repos.length === 0 && search" class="card-body empty">
            <span class="mdi mdi-magnify empty-icon"></span>
            <div>
              <p class="empty-title">{{ $t('registry.noImageMatch', { query: search }) }}</p>
              <p class="text-muted text-sm">
                <button class="link-btn" @click="search = ''; goToPage(0)">{{ $t('registry.clearTheFilter') }}</button>
              </p>
            </div>
          </div>

          <div v-else-if="repos.length === 0" class="card-body empty">
            <span class="mdi mdi-package-variant empty-icon"></span>
            <div>
              <p class="empty-title">{{ $t('registry.noImagesYet') }}</p>
              <i18n-t keypath="registry.emptyHint" tag="p" class="text-muted text-sm">
                <template #tab><a href="#" @click.prevent="setTab('connect')">{{ $t('registry.connect') }}</a></template>
              </i18n-t>
            </div>
          </div>

          <div v-else class="repo-list">
            <div v-for="r in repos" :key="r.name" class="repo">
              <div class="repo-head">
                <span class="mdi mdi-cube-outline repo-icon"></span>
                <button class="repo-name mono link" @click="openRepo(r.name)">{{ info.image_prefix }}/{{ r.name }}</button>
                <span class="badge badge-neutral">{{ $t('registry.tagCount', r.tag_count) }}</span>
                <span
                  v-if="usageByRepo.get(r.name)?.bytes"
                  class="badge badge-neutral"
                  :title="$t('registry.repoSizeTitle', { size: formatBytes(usageByRepo.get(r.name)!.exclusive_bytes) })"
                ><span class="mdi mdi-harddisk"></span> {{ formatBytes(usageByRepo.get(r.name)!.bytes) }}</span>
              </div>
              <div v-if="preview(r).length" class="tag-grid">
                <code v-for="t in preview(r)" :key="t" class="tag">{{ t }}</code>
                <button v-if="r.tag_count > preview(r).length" class="link-btn more-note" @click="openRepo(r.name)">
                  {{ $t('registry.moreCount', { n: r.tag_count - preview(r).length }) }}
                </button>
              </div>
              <p v-else class="text-muted text-sm no-tags">{{ $t('registry.emptyRepoHint') }}</p>
            </div>
          </div>
        </div>

        <Pagination :pageable="pageable" @page="goToPage" />
      </template>

      <!-- Connect -->
      <template v-else-if="activeTab === 'connect'">
        <div class="card mb-4">
          <div class="card-header"><h2>{{ $t('registry.connectionDetails') }}</h2></div>
          <div class="card-body details-grid">
            <div class="detail">
              <span class="detail-label">{{ $t('registry.registryHost') }}</span>
              <code class="mono">{{ info.host }}</code>
            </div>
            <div class="detail">
              <span class="detail-label">{{ $t('registry.yourNamespace') }}</span>
              <code class="mono">{{ info.namespace }}</code>
            </div>
            <div class="detail">
              <span class="detail-label">{{ $t('registry.imagePrefix') }}</span>
              <code class="mono">{{ info.image_prefix }}</code>
            </div>
          </div>
        </div>

        <div class="card">
          <div class="card-header"><h2>{{ $t('registry.pushAnImage') }}</h2></div>
          <div class="card-body">
            <ol class="steps">
              <li>
                <div class="step-label">{{ $t('registry.step1') }}</div>
                <i18n-t keypath="registry.loginHint" tag="p" class="text-muted text-sm"><template #link><router-link to="/api-keys">{{ $t('registry.apiToken') }}</router-link></template></i18n-t>
                <div class="snippet">
                  <code>docker login {{ info.host }} -u {{ info.namespace }} -p &lt;api-token&gt;</code>
                  <button class="btn-icon btn-icon-muted" :title="$t('registry.copy')" :aria-label="$t('registry.copy')" @click="copy(`docker login ${info.host} -u ${info.namespace} -p `)"><span class="mdi mdi-content-copy"></span></button>
                </div>
              </li>
              <li>
                <div class="step-label">{{ $t('registry.step2') }}</div>
                <div class="snippet">
                  <code>docker tag myapp {{ info.image_prefix }}/myapp:1.0</code>
                  <button class="btn-icon btn-icon-muted" :title="$t('registry.copy')" :aria-label="$t('registry.copy')" @click="copy(`docker tag myapp ${info.image_prefix}/myapp:1.0`)"><span class="mdi mdi-content-copy"></span></button>
                </div>
              </li>
              <li>
                <div class="step-label">{{ $t('registry.step3') }}</div>
                <div class="snippet">
                  <code>docker push {{ info.image_prefix }}/myapp:1.0</code>
                  <button class="btn-icon btn-icon-muted" :title="$t('registry.copy')" :aria-label="$t('registry.copy')" @click="copy(`docker push ${info.image_prefix}/myapp:1.0`)"><span class="mdi mdi-content-copy"></span></button>
                </div>
              </li>
            </ol>
            <div class="app-banner app-banner--info" style="margin-top: 16px">
              <span class="mdi mdi-information-outline app-banner-icon"></span>
              <div class="app-banner-content">
                <i18n-t keypath="registry.deployHint" tag="p" class="app-banner-text">
                  <template #image><code class="mono">{{ info.image_prefix }}/myapp:1.0</code></template>
                </i18n-t>
              </div>
            </div>
          </div>
        </div>
      </template>
    </template>

    <ConfirmDialog
      :open="!!freeSpace"
      :title="$t('registry.freeSpaceTitle')"
      :message="freeSpace?.count ? $t('registry.freeSpaceWould', { n: freeSpace.count, size: formatBytes(freeSpace.freed_bytes) }) : $t('registry.freeSpaceNothing')"
      :confirm-label="$t('action.delete')"
      variant="danger"
      :busy="freeSpaceBusy"
      :confirm-disabled="!freeSpace?.count"
      @confirm="confirmFreeSpace"
      @cancel="freeSpace = null"
    >
      <template v-if="freeSpace">
        <p class="text-muted text-sm">{{ $t('registry.freeSpaceRule', { n: freeSpace.keep, days: retention?.platform.min_age_days ?? 0 }) }}</p>
        <ul v-if="freeSpace.repositories.length" class="free-space-list text-sm">
          <li v-for="r in freeSpace.repositories" :key="r.repository">
            <code class="mono">{{ r.repository }}</code>: {{ r.count }}
            <span v-if="r.tags?.length" class="text-muted">({{ r.tags.slice(0, 6).join(', ') }}<template v-if="r.count > 6">, …</template>)</span>
            <span v-if="r.error" class="text-danger"> — {{ r.error }}</span>
          </li>
        </ul>
      </template>
    </ConfirmDialog>
  </div>
</template>

<style scoped>
.usage-source { margin: 6px 0 0; }
.quota-note { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin: 8px 0 0; }
.quota-note p { margin: 0; }
.free-space-list { margin: 10px 0 0; padding-left: 18px; }
.page-header { display: flex; align-items: center; gap: 12px; }
.host-pill {
  padding: 4px 10px; border-radius: var(--radius); background: var(--bg-tertiary);
  color: var(--text-secondary); font-size: 13px;
}
.tab .mdi { font-size: 15px; margin-right: 4px; }

/* Empty / disabled states */
.empty { display: flex; align-items: center; gap: 16px; }
.empty-icon { font-size: 36px; color: var(--text-muted); flex-shrink: 0; }
.empty-title { font-weight: 600; color: var(--text-primary); margin: 0 0 2px; }

/* Repositories */
.repos-header { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.repos-actions { display: flex; align-items: center; gap: 8px; }
.search { position: relative; }
.search .mdi { position: absolute; left: 10px; top: 50%; transform: translateY(-50%); color: var(--text-muted); pointer-events: none; }
.search .form-input { padding-left: 32px; width: 260px; max-width: 100%; }
.repo-list { display: flex; flex-direction: column; }
.repo-name.link {
  border: 0; background: none; padding: 0; font-family: inherit; font-size: 14px;
  color: var(--text-primary); cursor: pointer;
}
.repo-name.link:hover { color: var(--primary-500); text-decoration: underline; }
.more-note { align-self: center; }
.no-tags { margin: 8px 0 0; }
.link-btn { background: none; border: 0; padding: 0; font: inherit; color: var(--primary-500); cursor: pointer; }
.link-btn:hover { text-decoration: underline; }
.repo { padding: 14px 16px; border-top: 1px solid var(--border-primary); }
.repo:first-child { border-top: 0; }
.repo-head { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.usage { display: flex; flex-direction: column; gap: 8px; }
.usage-head { display: flex; align-items: baseline; gap: 12px; flex-wrap: wrap; }
.usage-label { font-size: 12px; color: var(--text-muted); }
.usage-value { font-size: 16px; font-weight: 600; color: var(--text-primary); }
.usage-when { margin-left: auto; }
.usage-bar { height: 8px; border-radius: 4px; background: var(--bg-tertiary); overflow: hidden; }
.usage-fill { height: 100%; background: var(--primary-500); transition: width 0.3s; }
.usage-fill.bar-warning { background: var(--warning-500); }
.usage-fill.bar-danger { background: var(--danger-500); }
.usage-hint { margin: 0; }
.retention { border-top: 1px solid var(--border-primary); padding-top: 10px; display: flex; flex-direction: column; gap: 8px; }
.retention p { margin: 0; }
.retention p .mdi { margin-right: 4px; }
.retention-form { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.retention-form .form-select { width: auto; }
.retention-keep { width: 90px; }
.repo-icon { color: var(--primary-500); font-size: 18px; }
.repo-name { font-size: 14px; color: var(--text-primary); }
.tag-grid { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 10px; align-items: center; }
.tag {
  display: inline-flex; align-items: center; padding: 3px 10px; font-size: 12px;
  color: var(--text-primary);
  background: var(--bg-tertiary); border: 1px solid var(--border-primary); border-radius: var(--radius);
}

/* Connect */
.details-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 16px; }
.detail { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
.detail-label { font-size: 12px; color: var(--text-muted); }
.detail code { overflow: hidden; text-overflow: ellipsis; }
.steps { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 16px; }
.step-label { font-weight: 600; color: var(--text-primary); font-size: 14px; margin-bottom: 4px; }
.snippet {
  display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-top: 6px;
  background: var(--bg-tertiary); border-radius: var(--radius); padding: 8px 12px;
  font-family: monospace; font-size: 13px; overflow-x: auto;
}
.snippet code { white-space: nowrap; }

.mono { font-family: monospace; }
.text-muted { color: var(--text-muted); }
.text-sm { font-size: 13px; }
.mdi-spin { animation: mdi-spin 0.9s linear infinite; }
@keyframes mdi-spin { to { transform: rotate(360deg); } }
</style>
