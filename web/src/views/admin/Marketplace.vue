<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  adminMarketplaceApi,
  type Insights,
  type InsightsPeriod,
  type MarketplaceSettings,
  type TemplateInsight,
  type TemplateInsightDetail,
  type TemplateInstallEvent,
} from '@/api/adminMarketplace'
import type { Pageable } from '@/api/types'
import { useNotificationStore } from '@/stores/notification'
import { useEntitlement } from '@/composables/useEntitlement'
import { fmtCount } from '@/utils/format'
import { fmtDateTime } from '@/utils/datetime'
import { relativeTime } from '@/utils/time'
import AppModal from '@/components/AppModal.vue'
import Pagination from '@/components/Pagination.vue'
import InstallActivityChart from '@/components/InstallActivityChart.vue'

type Tab = 'insights' | 'settings'

const route = useRoute()
const router = useRouter()
const notify = useNotificationStore()
const business = useEntitlement('business_features')

const tab = ref<Tab>(route.query.tab === 'settings' ? 'settings' : 'insights')
watch(tab, (t) => router.replace({ query: { ...route.query, tab: t === 'insights' ? undefined : t } }))

const periods: { value: InsightsPeriod; label: string }[] = [
  { value: '7d', label: 'Last 7 days' },
  { value: '30d', label: 'Last 30 days' },
  { value: '90d', label: 'Last 90 days' },
  { value: '12m', label: 'Last 12 months' },
]
const period = ref<InsightsPeriod>('30d')
const insights = ref<Insights | null>(null)
const loadingInsights = ref(false)
const search = ref('')
const source = ref('')
const inUseOnly = ref(false)

async function loadInsights() {
  loadingInsights.value = true
  try {
    insights.value = (await adminMarketplaceApi.insights(period.value)).data.data
  } catch (e) {
    notify.apiError(e)
  } finally {
    loadingInsights.value = false
  }
}
watch([() => business.has.value, period], ([on]) => { if (on) loadInsights() }, { immediate: true })

const sources = computed(() => [...new Set((insights.value?.templates ?? []).map(t => t.source))].sort())

const rows = computed(() => {
  const q = search.value.trim().toLowerCase()
  return (insights.value?.templates ?? []).filter(t =>
    (!q || t.name.toLowerCase().includes(q) || t.display_name.toLowerCase().includes(q)) &&
    (!source.value || t.source === source.value) &&
    (!inUseOnly.value || t.active > 0 || t.orphaned > 0))
})

function isMdi(icon?: string) {
  return !!icon && icon.startsWith('mdi-')
}

function sourceBadge(s: string) {
  return s === 'official' ? 'badge-info' : s === 'community' ? 'badge-secondary' : 'badge-neutral'
}

const detailFor = ref<TemplateInsight | null>(null)
const detail = ref<TemplateInsightDetail | null>(null)
const loadingDetail = ref(false)
const events = ref<TemplateInstallEvent[]>([])
const eventsPage = ref<Pageable>({ current_page: 0, size: 10, total_pages: 0, total_elements: 0, empty: true })

async function openDetail(t: TemplateInsight) {
  detailFor.value = t
  detail.value = null
  events.value = []
  loadingDetail.value = true
  try {
    detail.value = (await adminMarketplaceApi.template(t.name, period.value)).data.data
  } catch (e) {
    notify.apiError(e)
  } finally {
    loadingDetail.value = false
  }
  loadEvents(0)
}

async function loadEvents(page: number) {
  if (!detailFor.value) return
  try {
    const res = await adminMarketplaceApi.events(detailFor.value.name, page, eventsPage.value.size)
    events.value = res.data.data ?? []
    eventsPage.value = res.data.pageable
  } catch (e) {
    notify.apiError(e)
  }
}

const versionTotal = computed(() => (detail.value?.versions ?? []).reduce((n, v) => n + v.active, 0))

const actionLabel: Record<TemplateInstallEvent['action'], { text: string; badge: string }> = {
  installed: { text: 'Installed', badge: 'badge-success' },
  upgraded: { text: 'Upgraded', badge: 'badge-info' },
  uninstalled: { text: 'Uninstalled', badge: 'badge-neutral' },
  install_failed: { text: 'Install failed', badge: 'badge-danger' },
  upgrade_failed: { text: 'Upgrade failed', badge: 'badge-danger' },
}

function reasonLabel(r?: string) {
  return r === 'workspace_deleted' ? 'workspace deleted' : r === 'user' ? 'by a user' : r ?? ''
}

const settings = ref<MarketplaceSettings | null>(null)
const urlDraft = ref('')
const saving = ref(false)
const syncing = ref(false)

async function loadSettings() {
  try {
    settings.value = (await adminMarketplaceApi.settings()).data.data
    urlDraft.value = settings.value.url
  } catch (e) {
    notify.apiError(e)
  }
}
loadSettings()

const urlEditable = computed(() => !!settings.value && settings.value.enabled && !settings.value.pinned && settings.value.can_customize)
const urlDirty = computed(() => !!settings.value && urlDraft.value.trim() !== settings.value.url)

async function saveSettings() {
  saving.value = true
  try {
    settings.value = (await adminMarketplaceApi.updateSettings(urlDraft.value.trim())).data.data
    urlDraft.value = settings.value.url
    notify.success('Marketplace source saved; syncing now')
  } catch (e) {
    notify.apiError(e)
  } finally {
    saving.value = false
  }
}

async function syncNow() {
  syncing.value = true
  try {
    settings.value = (await adminMarketplaceApi.sync()).data.data
    if (settings.value.last_error) notify.error('Sync failed')
    else notify.success('Catalog synced')
  } catch (e) {
    notify.apiError(e)
  } finally {
    syncing.value = false
  }
}
</script>

<template>
  <div>
    <div class="page-header">
      <div>
        <h1>Marketplace</h1>
        <p class="text-muted">How templates are used on this platform, and where the catalog comes from.</p>
      </div>
      <select v-if="tab === 'insights' && business.has.value" v-model="period" class="form-select" style="width: auto" aria-label="Period">
        <option v-for="p in periods" :key="p.value" :value="p.value">{{ p.label }}</option>
      </select>
    </div>

    <div class="tabs" role="tablist">
      <button class="tab" :class="{ active: tab === 'insights' }" role="tab" @click="tab = 'insights'">Insights</button>
      <button class="tab" :class="{ active: tab === 'settings' }" role="tab" @click="tab = 'settings'">Settings</button>
    </div>

    <template v-if="tab === 'insights'">
      <div v-if="!business.has.value" class="card">
        <div class="empty-state" style="padding: 28px">
          <span class="mdi mdi-lock-outline" style="font-size: 32px; color: var(--text-muted)"></span>
          <h3>Business and Enterprise</h3>
          <p class="text-muted">Template insights need a Business or Enterprise license. Install history is still recorded, so it is all here once you upgrade.</p>
          <router-link to="/admin/license" class="btn btn-secondary btn-sm">View license</router-link>
        </div>
      </div>

      <template v-else>
        <div v-if="insights" class="stats-grid">
          <div class="stat-card">
            <div class="stat-label">Active installations</div>
            <div class="stat-value">{{ insights.summary.active.toLocaleString() }}</div>
            <div class="stat-sub">{{ insights.summary.in_use }} of {{ insights.summary.templates }} templates in use</div>
          </div>
          <div class="stat-card">
            <div class="stat-label">Installs</div>
            <div class="stat-value">{{ insights.summary.installs.toLocaleString() }}</div>
            <div class="stat-sub">{{ insights.summary.upgrades.toLocaleString() }} upgrades in the period</div>
          </div>
          <div class="stat-card">
            <div class="stat-label">Uninstalls</div>
            <div class="stat-value">{{ insights.summary.uninstalls.toLocaleString() }}</div>
            <div class="stat-sub">in the period</div>
          </div>
          <div class="stat-card">
            <div class="stat-label">Failures</div>
            <div class="stat-value">{{ insights.summary.failures.toLocaleString() }}</div>
            <div class="stat-sub">installs and upgrades that did not finish</div>
          </div>
          <div class="stat-card">
            <div class="stat-label">Need attention</div>
            <div class="stat-value">{{ (insights.summary.outdated + insights.summary.orphaned).toLocaleString() }}</div>
            <div class="stat-sub">{{ insights.summary.outdated }} outdated · {{ insights.summary.orphaned }} orphaned</div>
          </div>
        </div>

        <div class="card">
          <div class="card-header filters">
            <input v-model="search" class="form-input" placeholder="Search templates" aria-label="Search templates" />
            <select v-model="source" class="form-select" aria-label="Source">
              <option value="">All sources</option>
              <option v-for="s in sources" :key="s" :value="s">{{ s }}</option>
            </select>
            <label class="inline-check"><input v-model="inUseOnly" type="checkbox" /> In use only</label>
          </div>
          <div v-if="loadingInsights && !insights" class="card-body"><span class="spinner"></span></div>
          <div v-else-if="rows.length === 0" class="empty-state" style="padding: 28px">
            <span class="mdi mdi-storefront-outline" style="font-size: 32px; color: var(--text-muted)"></span>
            <h3>No templates match</h3>
            <p class="text-muted">Change the filters, or check the catalog on the Settings tab.</p>
          </div>
          <div v-else class="table-wrapper">
            <table>
              <thead>
                <tr>
                  <th>Template</th>
                  <th>Source</th>
                  <th class="text-right">Active</th>
                  <th class="text-right">Installs</th>
                  <th class="text-right">Uninstalls</th>
                  <th class="text-right">Failures</th>
                  <th class="text-right" title="Across all platforms that share anonymous usage">All platforms</th>
                  <th>Last installed</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="t in rows" :key="t.name" class="clickable" tabindex="0" @click="openDetail(t)" @keydown.enter="openDetail(t)">
                  <td>
                    <span class="tpl">
                      <span class="tpl-icon">
                        <img v-if="t.icon && !isMdi(t.icon)" :src="t.icon" alt="" />
                        <span v-else class="mdi" :class="isMdi(t.icon) ? t.icon : 'mdi-package-variant'"></span>
                      </span>
                      <span class="cell-text">
                        <span class="cell-title">
                          {{ t.display_name || t.name }}
                          <span v-if="t.verified" class="mdi mdi-shield-check-outline verified" title="Verified publisher"></span>
                        </span>
                        <span class="cell-sub">
                          <span class="mono">{{ t.name }}</span>
                          <span v-if="t.version"> · {{ t.version }}</span>
                          <span v-if="t.deprecated" class="badge badge-warning">deprecated</span>
                          <span v-if="!t.in_catalog" class="badge badge-neutral" title="Installed but no longer in the catalog">not in catalog</span>
                        </span>
                      </span>
                    </span>
                  </td>
                  <td><span class="badge" :class="sourceBadge(t.source)">{{ t.source }}</span></td>
                  <td class="text-right">
                    <span class="cell-text">
                      <span class="cell-title">{{ t.active }}</span>
                      <span v-if="t.outdated || t.orphaned" class="cell-sub">
                        <span v-if="t.outdated">{{ t.outdated }} outdated</span>
                        <span v-if="t.outdated && t.orphaned"> · </span>
                        <span v-if="t.orphaned">{{ t.orphaned }} orphaned</span>
                      </span>
                    </span>
                  </td>
                  <td class="text-right">{{ t.installs || '—' }}</td>
                  <td class="text-right">{{ t.uninstalls || '—' }}</td>
                  <td class="text-right" :class="{ 'text-danger': t.failures }">{{ t.failures || '—' }}</td>
                  <td class="text-right">
                    <span v-if="t.global_installs" class="cell-text">
                      <span class="cell-title">{{ fmtCount(t.global_installs) }}</span>
                      <span class="cell-sub">{{ fmtCount(t.global_active ?? 0) }} active</span>
                    </span>
                    <span v-else class="text-muted">—</span>
                  </td>
                  <td>
                    <span v-if="t.last_installed_at" :title="fmtDateTime(t.last_installed_at)">{{ relativeTime(t.last_installed_at) }}</span>
                    <span v-else class="text-muted">never</span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
        <p class="form-hint mt-4">
          Active counts installations that still have an application or database. Orphaned ones lost all of them outside the marketplace and are counted apart.
          All platforms comes from anonymous usage reports and lags by up to a day.
        </p>
      </template>
    </template>

    <template v-else>
      <div class="card">
        <div class="card-header"><h2>Catalog source</h2></div>
        <div v-if="!settings" class="card-body"><span class="spinner"></span></div>
        <div v-else class="card-body">
          <div v-if="!settings.enabled" class="notice">
            <span class="mdi mdi-alert-outline"></span>
            The marketplace is turned off by <code>MIABI_MARKETPLACE_ENABLED=false</code>. Workspaces see no templates.
          </div>

          <div class="form-group">
            <label class="form-label" for="mp-url">Marketplace URL</label>
            <input id="mp-url" v-model="urlDraft" class="form-input mono" :placeholder="settings.official_url" :disabled="!urlEditable" />
            <p v-if="settings.pinned" class="form-hint">Set by <code>MIABI_MARKETPLACE_URL</code>; change it there.</p>
            <p v-else-if="!settings.can_customize" class="form-hint">
              A custom marketplace needs an Enterprise license with a private registry. This platform uses the official one.
            </p>
            <p v-else class="form-hint">Leave empty for the official marketplace. A JSON export URL also works.</p>
          </div>

          <dl class="kv">
            <dt>Syncing from</dt>
            <dd class="mono">{{ settings.active_url || '—' }}</dd>
            <dt>Templates</dt>
            <dd>{{ settings.templates }}</dd>
            <dt>Last sync</dt>
            <dd>
              <span v-if="settings.synced_at" :title="fmtDateTime(settings.synced_at)">{{ relativeTime(settings.synced_at) }}</span>
              <span v-else class="text-muted">never</span>
              <span class="text-muted"> · every 15 minutes</span>
            </dd>
            <template v-if="settings.last_error">
              <dt>Last error</dt>
              <dd class="text-danger">{{ settings.last_error }}</dd>
            </template>
          </dl>
          <p v-if="settings.using_official_fallback" class="form-hint">The custom marketplace could not be reached, so the official catalog is shown meanwhile.</p>
        </div>
        <div v-if="settings" class="card-footer">
          <button class="btn btn-secondary" :disabled="!settings.enabled || syncing" @click="syncNow">
            <span class="mdi mdi-sync" :class="{ 'mdi-spin': syncing }"></span> Sync now
          </button>
          <button v-if="urlEditable" class="btn btn-primary" :disabled="!urlDirty || saving" @click="saveSettings">Save</button>
        </div>
      </div>
    </template>

    <Teleport to="body">
      <AppModal v-if="detailFor" max-width="860px" @close="detailFor = null">
        <div class="modal-header">
          <h3>
            {{ detailFor.display_name || detailFor.name }}
            <span v-if="detailFor.verified" class="mdi mdi-shield-check-outline verified" title="Verified publisher"></span>
          </h3>
          <button class="btn-icon btn-icon-muted" aria-label="Close" @click="detailFor = null"><span class="mdi mdi-close"></span></button>
        </div>
        <div class="modal-body">
          <div v-if="loadingDetail" class="card-body"><span class="spinner"></span></div>
          <template v-else-if="detail">
            <div class="mini-stats">
              <div><span>{{ detail.template.active }}</span>active</div>
              <div><span>{{ detail.template.outdated }}</span>outdated</div>
              <div><span>{{ detail.template.orphaned }}</span>orphaned</div>
              <div><span>{{ detail.template.upgrades }}</span>upgrades</div>
              <div><span :class="{ 'text-danger': detail.template.failures }">{{ detail.template.failures }}</span>failures</div>
            </div>

            <section class="detail-section">
              <h4>Activity · {{ periods.find(p => p.value === period)?.label.toLowerCase() }}</h4>
              <InstallActivityChart :daily="detail.daily" />
            </section>

            <section v-if="detail.versions.length" class="detail-section">
              <h4>Versions in use</h4>
              <div v-for="v in detail.versions" :key="v.version" class="version-row">
                <span class="mono">{{ v.version }}</span>
                <span><span v-if="v.version === detail.template.version" class="badge badge-success">latest</span></span>
                <span class="version-bar"><span :style="{ width: `${(v.active / Math.max(1, versionTotal)) * 100}%` }"></span></span>
                <span class="text-muted">{{ v.active }}</span>
              </div>
            </section>

            <section class="detail-section">
              <h4>Installations ({{ detail.installs.length }})</h4>
              <p v-if="!detail.installs.length" class="text-muted">None right now.</p>
              <div v-else class="table-wrapper">
                <table>
                  <thead><tr><th>Workspace</th><th>Name</th><th>Version</th><th>Status</th><th>Installed</th></tr></thead>
                  <tbody>
                    <tr v-for="i in detail.installs" :key="i.id">
                      <td><router-link :to="`/admin/workspaces/${i.workspace_id}`" @click="detailFor = null">{{ i.workspace_name || `#${i.workspace_id}` }}</router-link></td>
                      <td>{{ i.display_name || '—' }}</td>
                      <td>
                        <span class="mono">{{ i.version }}</span>
                        <span v-if="i.outdated" class="badge badge-warning">outdated</span>
                      </td>
                      <td>
                        <span v-if="i.status === 'live'" class="badge badge-success">live</span>
                        <span v-else class="badge badge-neutral" title="Its applications and databases were removed outside the marketplace">orphaned</span>
                      </td>
                      <td :title="fmtDateTime(i.installed_at)">{{ relativeTime(i.installed_at) }}</td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </section>

            <section class="detail-section">
              <h4>History</h4>
              <p v-if="!events.length" class="text-muted">No events recorded.</p>
              <template v-else>
                <div class="table-wrapper">
                  <table>
                    <thead><tr><th>When</th><th>Event</th><th>Version</th><th>Workspace</th></tr></thead>
                    <tbody>
                      <tr v-for="e in events" :key="e.id">
                        <td :title="fmtDateTime(e.occurred_at)">{{ relativeTime(e.occurred_at) }}</td>
                        <td>
                          <span class="badge" :class="actionLabel[e.action].badge">{{ actionLabel[e.action].text }}</span>
                          <span v-if="e.reason" class="text-muted"> {{ reasonLabel(e.reason) }}</span>
                          <div v-if="e.error" class="cell-sub text-danger event-error">{{ e.error }}</div>
                        </td>
                        <td class="mono">
                          <template v-if="e.from_version">{{ e.from_version }} → </template>{{ e.version || '—' }}
                        </td>
                        <td>#{{ e.workspace_id }}</td>
                      </tr>
                    </tbody>
                  </table>
                </div>
                <Pagination :pageable="eventsPage" @page="loadEvents" />
              </template>
            </section>
          </template>
        </div>
      </AppModal>
    </Teleport>
  </div>
</template>

<style scoped>
.filters { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; }
.filters .form-input { max-width: 260px; }
.filters .form-select { width: auto; }
.inline-check { display: inline-flex; align-items: center; gap: 6px; font-size: 13px; color: var(--text-secondary); }
.clickable { cursor: pointer; }
.tpl { display: inline-flex; align-items: center; gap: 10px; }
.tpl-icon {
  width: 32px; height: 32px; border-radius: var(--radius-sm); background: var(--bg-tertiary);
  display: inline-flex; align-items: center; justify-content: center; flex-shrink: 0; overflow: hidden; font-size: 18px; color: var(--text-tertiary);
}
.tpl-icon img { width: 22px; height: 22px; object-fit: contain; }
.cell-sub .badge { margin-left: 6px; }
.verified { color: var(--success-600); font-size: 15px; }
.kv { display: grid; grid-template-columns: 140px 1fr; gap: 8px 16px; margin: 8px 0 0; font-size: 14px; }
.kv dt { color: var(--text-muted); }
.kv dd { margin: 0; word-break: break-all; }
.card-footer { display: flex; justify-content: flex-end; gap: 8px; padding: 14px 24px; border-top: 1px solid var(--border-primary); }
.notice { display: flex; gap: 8px; align-items: flex-start; padding: 10px 12px; margin-bottom: 16px; border-radius: var(--radius-sm); background: var(--warning-50); color: var(--warning-700); font-size: 13px; }
.mini-stats { display: grid; grid-template-columns: repeat(5, 1fr); gap: 8px; margin-bottom: 20px; }
.mini-stats div { background: var(--bg-secondary); border-radius: var(--radius-sm); padding: 10px 12px; font-size: 12px; color: var(--text-muted); }
.mini-stats span { display: block; font-size: 20px; font-weight: 700; color: var(--text-primary); }
.detail-section { margin-bottom: 24px; }
.detail-section h4 { font-size: 13px; font-weight: 600; color: var(--text-secondary); margin: 0 0 10px; }
.version-row { display: grid; grid-template-columns: 110px auto 1fr 40px; align-items: center; gap: 10px; font-size: 13px; padding: 4px 0; }
.version-row .badge { justify-self: start; }
.version-bar { height: 6px; background: var(--bg-tertiary); border-radius: 3px; overflow: hidden; }
.version-bar span { display: block; height: 100%; background: var(--text-tertiary); border-radius: 3px; }
.event-error { white-space: normal; max-width: 420px; }
@media (max-width: 640px) {
  .mini-stats { grid-template-columns: repeat(3, 1fr); }
}
</style>
