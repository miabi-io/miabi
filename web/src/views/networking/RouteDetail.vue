<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { storeToRefs } from 'pinia'
import { useWorkspaceStore } from '@/stores/workspace'
import { useNotificationStore } from '@/stores/notification'
import { routeApi } from '@/api/routes'
import { appApi } from '@/api/apps'
import { middlewareApi } from '@/api/middlewares'
import type { Route, Application, Middleware } from '@/api/types'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import RouteFlow from '@/components/routes/RouteFlow.vue'
import { MAINTENANCE_HTML_MAX, htmlBytes, maintenancePageTemplate } from '@/utils/maintenancePage'

const route = useRoute()
const { t, locale } = useI18n()
const router = useRouter()
const ws = useWorkspaceStore()
const notify = useNotificationStore()
const { currentWorkspaceId } = storeToRefs(ws)

const routeId = computed(() => Number(route.params.id))
const item = ref<Route | null>(null)
const app = ref<Application | null>(null)
const loading = ref(false)
const showDelete = ref(false)
const deleting = ref(false)
type Tab = 'overview' | 'flow' | 'settings'
// In the URL, so reload, Back and a shared link land on the same tab; replace keeps tabs out of history.
const tab = computed<Tab>({
  get: () => (route.query.tab === 'settings' || route.query.tab === 'flow' ? route.query.tab : 'overview'),
  set: (v) => {
    if (v !== tab.value) router.replace({ query: { ...route.query, tab: v === 'overview' ? undefined : v } })
  },
})

// ?from=app:<id> says the visit started on that app's Routes tab, which is where Back should return.
const fromAppId = computed(() => {
  const m = /^app:(\d+)$/.exec(String(route.query.from ?? ''))
  return m ? Number(m[1]) : null
})
const backLabel = computed(() =>
  fromAppId.value ? (app.value?.id === fromAppId.value ? app.value.name : t('routes.backToApp')) : t('routes.allRoutes'),
)
// Going back in history keeps the list's filters or the app's tab; a direct link has nothing to go back to.
function goBack() {
  const prev = router.options.history.state.back
  const target = fromAppId.value ? `/apps/${fromAppId.value}` : '/routes'
  if (typeof prev === 'string' && prev.startsWith(target)) {
    router.back()
    return
  }
  router.push(fromAppId.value ? { path: target, query: { tab: 'routes' } } : { path: target })
}

const tabs = [
  { key: 'overview', label: 'routes.overview' },
  { key: 'flow', label: 'routes.flow.tab' },
  { key: 'settings', label: 'routes.settings' },
] as const

// Canary state (read-only; rollout is managed from the application's settings).
const canaryActive = computed(() => !!app.value?.canary_release_id)
// What the 5s poll can see change that the Flow tab draws; the tab refetches its model when this moves.
const flowRevision = computed(() => JSON.stringify([
  item.value?.updated_at, item.value?.status, item.value?.enabled, item.value?.maintenance?.enabled,
  app.value?.current_release_id, app.value?.canary_release_id, app.value?.canary_weight,
  app.value?.canary_exclusive, app.value?.canary_match, app.value?.status,
  app.value?.canary_mode, app.value?.canary_paused_at, app.value?.canary_pause_reason, app.value?.canary_next_step_at,
]))
const canaryWeight = computed(() => app.value?.canary_weight ?? 0)
const stableWeight = computed(() => (canaryActive.value ? 100 - canaryWeight.value : 100))
let poll: ReturnType<typeof setInterval> | null = null

// Works without editing the route, including on generated external-access routes.
const allMiddlewares = ref<Middleware[]>([])
const selectedMw = ref('')
const mwBusy = ref(false)
const attachedMw = computed(() => item.value?.middlewares || [])
const chain = ref<string[]>([])
const chainDirty = computed(() => chain.value.join('\u0000') !== attachedMw.value.join('\u0000'))
const mwType = (name: string) => allMiddlewares.value.find((m) => m.name === name)?.type || ''
function syncChain(r: Route | null) {
  chain.value = [...(r?.middlewares || [])]
}
function moveMw(from: number, to: number) {
  if (to < 0 || to >= chain.value.length) return
  const next = [...chain.value]
  const [m] = next.splice(from, 1)
  next.splice(to, 0, m)
  chain.value = next
}
async function saveChain() {
  if (!currentWorkspaceId.value || !item.value) return
  mwBusy.value = true
  try {
    item.value = (await routeApi.setMiddlewares(currentWorkspaceId.value, item.value.id, chain.value)).data.data
    syncChain(item.value)
    notify.success(t('notify.routeDetail.orderSaved'))
  } catch (e) {
    notify.apiError(e)
  } finally {
    mwBusy.value = false
  }
}
const availableMw = computed(() => allMiddlewares.value.filter((m) => !attachedMw.value.includes(m.name)))

const port = computed(() => item.value?.target_port || app.value?.port || 80)
// Prefer the backend resolved server-side; fall back to the in-network alias for display.
const stableEndpoint = computed(() => item.value?.backends?.[0] || (app.value ? `http://mb-app-${app.value.id}:${port.value}` : ''))
const canaryEndpoint = computed(() => item.value?.backends?.[1] || (app.value ? `http://mb-app-${app.value.id}-canary:${port.value}` : ''))

// dns_target is the public IP of the gateway terminating this route, resolved server-side.
const hosts = computed(() => (item.value?.hosts || []).filter((h: string) => !!h.trim()))
function hostUrl(host: string): string {
  const scheme = item.value && item.value.tls_mode !== 'none' ? 'https' : 'http'
  const path = item.value?.path && item.value.path !== '/' ? item.value.path : ''
  return `${scheme}://${host}${path}`
}
// Planned server-side: an A and an AAAA per IP family, or a CNAME, with www aliasing its bare name.
const dnsRecords = computed(() => item.value?.dns_records ?? [])

async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    notify.success(t('notify.common.copiedToClipboard'))
  } catch {
    notify.error(t('notify.routeDetail.couldNotCopy'))
  }
}

const maintenanceOn = computed(() => item.value?.maintenance?.enabled === true)
const mtStatus = ref<number | undefined>(undefined)
const mtMessage = ref('')
const mtHtml = ref('')
const htmlSource = ref(false)
const mtBusy = ref(false)
const secBusy = ref(false)
const previewAs = ref<'text' | 'json' | 'xml'>('text')

const GATEWAY_DEFAULT_STATUS = 503
const GATEWAY_DEFAULT_MESSAGE = '503 Service temporarily unavailable'
const STATUS_TEXT: Record<number, string> = {
  400: 'Bad Request', 401: 'Unauthorized', 403: 'Forbidden', 404: 'Not Found',
  418: "I'm a teapot", 429: 'Too Many Requests', 500: 'Internal Server Error',
  502: 'Bad Gateway', 503: 'Service Unavailable', 504: 'Gateway Timeout',
}

function syncMaintenanceForm(r: Route | null) {
  mtStatus.value = r?.maintenance?.status_code || undefined
  mtMessage.value = r?.maintenance?.message || ''
  mtHtml.value = r?.maintenance?.html || ''
}

const mtDirty = computed(() => {
  const saved = item.value?.maintenance
  return (mtStatus.value || 0) !== (saved?.status_code || 0) || mtMessage.value !== (saved?.message || '')
    || mtHtml.value.trim() !== (saved?.html || '')
})
const htmlSize = computed(() => htmlBytes(mtHtml.value))
const htmlTooLarge = computed(() => htmlSize.value > MAINTENANCE_HTML_MAX)
const hasHtml = computed(() => mtHtml.value.trim() !== '')
function insertTemplate() {
  mtHtml.value = maintenancePageTemplate({
    app: item.value?.display_name || app.value?.name || item.value?.name || '',
    heading: t('routes.htmlTemplateHeading'),
    message: mtMessage.value.trim() && !messageIsJson.value ? mtMessage.value.trim() : t('routes.htmlTemplateMessage'),
    lang: locale.value,
    labels: {
      badge: t('routes.htmlTemplateBadge'),
      checkAgain: t('routes.htmlTemplateCheckAgain'),
      refreshHint: t('routes.htmlTemplateRefresh'),
      hostedOn: t('routes.htmlTemplateHostedOn'),
    },
  })
  htmlSource.value = false
  previewAs.value = 'text'
}
const statusInvalid = computed(() => {
  const v = mtStatus.value
  return v !== undefined && v !== null && String(v) !== '' && (v < 400 || v > 599)
})
const effectiveStatus = computed(() => mtStatus.value || GATEWAY_DEFAULT_STATUS)
const effectiveMessage = computed(() => mtMessage.value.trim() || GATEWAY_DEFAULT_MESSAGE)
const messageIsJson = computed(() => {
  try {
    JSON.parse(effectiveMessage.value)
    return true
  } catch {
    return false
  }
})
const previewContentType = computed(() =>
  previewAs.value === 'json' ? 'application/json'
    : previewAs.value === 'xml' ? 'application/xhtml+xml'
      : hasHtml.value ? 'text/html; charset=utf-8' : 'text/plain; charset=utf-8',
)
function escapeXml(v: string): string {
  return v.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;')
}
const previewBody = computed(() => {
  const code = effectiveStatus.value
  const msg = effectiveMessage.value
  if (previewAs.value === 'json') {
    return messageIsJson.value ? msg : JSON.stringify({ success: false, statusCode: code, error: msg }, null, 2)
  }
  if (previewAs.value === 'xml') {
    return `<?xml version="1.0" encoding="UTF-8"?>\n<error>\n  <success>false</success>\n  <statusCode>${code}</statusCode>\n  <error>${escapeXml(msg)}</error>\n</error>`
  }
  return msg
})
const previewStatusLine = computed(
  () => `HTTP/1.1 ${effectiveStatus.value} ${STATUS_TEXT[effectiveStatus.value] || ''}`.trimEnd(),
)

async function load(force = false) {
  const wid = currentWorkspaceId.value
  if (!wid || !routeId.value) return
  loading.value = true
  const keepEdits = !force && mtDirty.value
  const keepOrder = !force && chainDirty.value
  try {
    item.value = (await routeApi.get(wid, routeId.value)).data.data
    if (!keepEdits) syncMaintenanceForm(item.value)
    if (!keepOrder) syncChain(item.value)
    app.value = (await appApi.get(wid, item.value.application_id)).data.data
  } catch (e) {
    notify.apiError(e)
    router.replace('/routes')
  } finally {
    loading.value = false
  }
}

// Kept out of the 5s route poll.
async function loadMiddlewares() {
  const wid = currentWorkspaceId.value
  if (!wid) return
  try {
    allMiddlewares.value = (await middlewareApi.list(wid)).data.data || []
  } catch {
    /* non-fatal: the picker just shows empty */
  }
}

async function attachMiddleware() {
  if (!currentWorkspaceId.value || !item.value || !selectedMw.value) return
  const name = selectedMw.value
  mwBusy.value = true
  try {
    item.value = (await routeApi.attachMiddleware(currentWorkspaceId.value, item.value.id, name)).data.data
    syncChain(item.value)
    selectedMw.value = ''
    notify.success(t('notify.routeDetail.attached', { name }))
  } catch (e) {
    notify.apiError(e)
  } finally {
    mwBusy.value = false
  }
}

async function detachMiddleware(name: string) {
  if (!currentWorkspaceId.value || !item.value) return
  mwBusy.value = true
  try {
    item.value = (await routeApi.detachMiddleware(currentWorkspaceId.value, item.value.id, name)).data.data
    syncChain(item.value)
    notify.success(t('notify.routeDetail.detached', { name }))
  } catch (e) {
    notify.apiError(e)
  } finally {
    mwBusy.value = false
  }
}

watch([routeId, currentWorkspaceId], () => {
  load(true)
  loadMiddlewares()
  if (poll) clearInterval(poll)
  poll = setInterval(() => load(), 5000) // reflect async canary deploy / weight changes
}, { immediate: true })
onBeforeUnmount(() => { if (poll) clearInterval(poll) })

async function toggleEnabled() {
  if (!currentWorkspaceId.value || !item.value) return
  const r = item.value
  try {
    await routeApi.setEnabled(currentWorkspaceId.value, r.id, !r.enabled)
    notify.success(t(r.enabled ? 'notify.routeDetail.disabled' : 'notify.routeDetail.enabled'))
    await load()
  } catch (e) {
    notify.apiError(e)
  }
}


async function setSecurity(body: { exploit_protection?: boolean }) {
  if (!currentWorkspaceId.value || !item.value) return
  secBusy.value = true
  try {
    await routeApi.setSecurity(currentWorkspaceId.value, item.value.id, body)
    notify.success(t('notify.routeDetail.securityUpdated'))
    await load(true)
  } catch (e) {
    notify.apiError(e)
  } finally {
    secBusy.value = false
  }
}

async function saveMaintenance(enabled: boolean, toggled = true) {
  if (!currentWorkspaceId.value || !item.value) return
  mtBusy.value = true
  try {
    await routeApi.setMaintenance(currentWorkspaceId.value, item.value.id, {
      enabled,
      status_code: mtStatus.value || 0,
      message: mtMessage.value || '',
      html: mtHtml.value.trim(),
    })
    notify.success(t(!toggled ? 'notify.routeDetail.maintenanceSaved' : enabled ? 'notify.routeDetail.maintenanceOn' : 'notify.routeDetail.maintenanceOff'))
    await load(true)
  } catch (e) {
    notify.apiError(e)
  } finally {
    mtBusy.value = false
  }
}

async function removeRoute() {
  if (!currentWorkspaceId.value || !item.value) return
  deleting.value = true
  try {
    await routeApi.remove(currentWorkspaceId.value, item.value.id)
    notify.success(t('notify.routeDetail.deleted'))
    router.replace(fromAppId.value ? { path: `/apps/${fromAppId.value}`, query: { tab: 'routes' } } : '/routes')
  } catch (e) {
    notify.apiError(e)
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <div v-if="item">
    <div class="page-header">
      <div class="title-group">
        <button class="btn-icon btn-icon-muted" :title="backLabel" :aria-label="backLabel" @click="goBack">
          <span class="mdi mdi-arrow-left"></span>
        </button>
        <div>
          <button class="back-link" @click="goBack">{{ backLabel }}</button>
          <h1>{{ item.display_name || item.name }}</h1>
          <span class="cell-sub">{{ item.path }} · {{ app?.name || $t('routes.appFallback', { id: item.application_id }) }}</span>
        </div>
        <span class="badge badge-dot" :class="item.enabled ? 'badge-success' : 'badge-neutral'">
          {{ item.enabled ? $t('routes.state.enabled') : $t('routes.state.disabled') }}
        </span>
        <span v-if="item.generated" class="badge badge-info badge-dot" :title="$t('routes.generatedHint')">{{ $t('routes.autoGenerated') }}</span>
        <button
          v-if="maintenanceOn"
          type="button"
          class="badge badge-warning badge-dot badge-link"
          :title="$t('routes.maintenanceOpenHint')"
          @click="tab = 'settings'"
        >{{ $t('routes.maintenance') }}</button>
        <span v-if="canaryActive" class="badge badge-warning badge-dot">{{ $t('routes.canaryBadge', { weight: canaryWeight }) }}</span>
      </div>
    </div>

    <div class="tabs">
      <button v-for="t in tabs" :key="t.key" class="tab" :class="{ active: tab === t.key }" @click="tab = t.key">
        {{ $t(t.label) }}
      </button>
    </div>

    <!-- Overview -->
    <div v-if="tab === 'overview'">
      <div class="card mb-4">
        <div class="card-header"><h2>{{ $t('routes.configuration') }}</h2></div>
        <div class="card-body detail-list">
          <div class="detail-row"><span class="detail-key">{{ $t('routes.application') }}</span><span>{{ app?.name || `#${item.application_id}` }}</span></div>
          <div class="detail-row"><span class="detail-key">{{ $t('routes.path') }}</span><span class="mono">{{ item.path }}</span></div>
          <div class="detail-row">
            <span class="detail-key">{{ $t('routes.hosts') }}</span>
            <span v-if="hosts.length" class="host-links">
              <a v-for="h in hosts" :key="h" class="host-link" :href="hostUrl(h)" target="_blank" rel="noopener">
                {{ h }}<span class="mdi mdi-open-in-new"></span>
              </a>
            </span>
            <span v-else>—</span>
          </div>
          <div class="detail-row"><span class="detail-key">{{ $t('routes.methods') }}</span><span>{{ (item.methods || []).join(', ') || $t('routes.flow.allMethods') }}</span></div>
          <div class="detail-row"><span class="detail-key">{{ $t('routes.targetPort') }}</span><span class="mono">{{ port }}</span></div>
          <div class="detail-row">
            <span class="detail-key">TLS</span>
            <span><span class="badge badge-neutral">{{ item.tls_mode }}</span><span v-if="item.has_custom_cert" class="text-muted text-sm" style="margin-left: 8px">{{ $t('routes.customCert') }}</span></span>
          </div>
        </div>
      </div>

      <!-- Middlewares: attach/detach without editing the route (generated routes too). -->
      <div class="card mb-4">
        <div class="card-header"><h2>{{ $t('routes.middlewares') }}</h2></div>
        <div class="card-body">
          <p class="text-muted text-sm" style="margin-top: 0">{{ $t('routes.middlewaresHint') }} <template v-if="item.generated">{{ $t('routes.middlewaresOnGeneratedHint') }}</template>
          </p>
          <ol v-if="chain.length" class="mw-chain">
            <li v-for="(m, i) in chain" :key="m" class="mw-chain-item">
              <span class="mw-pos">{{ i + 1 }}</span>
              <span class="mw-name">{{ m }}</span>
              <span v-if="mwType(m)" class="badge badge-neutral mw-type">{{ mwType(m) }}</span>
              <span v-if="ws.canEdit" class="mw-move">
                <button
                  class="btn-icon btn-icon-muted"
                  :disabled="mwBusy || i === 0"
                  :title="$t('routes.moveEarlier')"
                  :aria-label="$t('routes.moveEarlier')"
                  @click="moveMw(i, i - 1)"
                ><span class="mdi mdi-arrow-up"></span></button>
                <button
                  class="btn-icon btn-icon-muted"
                  :disabled="mwBusy || i === chain.length - 1"
                  :title="$t('routes.moveLater')"
                  :aria-label="$t('routes.moveLater')"
                  @click="moveMw(i, i + 1)"
                ><span class="mdi mdi-arrow-down"></span></button>
                <button
                  class="btn-icon btn-icon-danger"
                  :disabled="mwBusy || chainDirty"
                  :title="chainDirty ? $t('routes.saveOrderFirst') : $t('routes.detachMiddleware')"
                  :aria-label="$t('routes.detachMiddleware')"
                  @click="detachMiddleware(m)"
                ><span class="mdi mdi-close"></span></button>
              </span>
            </li>
          </ol>
          <p v-else class="text-muted text-sm mw-empty">{{ $t('routes.noMiddlewaresAttached') }}</p>

          <p v-if="chain.length > 1" class="text-muted text-sm mw-order-hint">
            <span class="mdi mdi-information-outline"></span>
            <i18n-t keypath="routes.chainHint" tag="span"><template #first><strong>{{ chain[0] }}</strong></template></i18n-t>
          </p>

          <div v-if="chainDirty" class="mw-chain-actions">
            <button class="btn btn-secondary btn-sm" :disabled="mwBusy" @click="syncChain(item)">{{ $t('routes.discard') }}</button>
            <button class="btn btn-primary btn-sm" :disabled="mwBusy" @click="saveChain">
              {{ mwBusy ? $t('action.saving') : $t('routes.saveOrder') }}
            </button>
          </div>

          <div v-if="ws.canEdit" class="mw-attach">
            <select v-model="selectedMw" class="input mw-select form-select" :disabled="mwBusy || chainDirty || !availableMw.length">
              <option value="">{{ availableMw.length ? $t('routes.selectMiddleware') : $t('routes.noMoreMiddlewares') }}</option>
              <option v-for="m in availableMw" :key="m.id" :value="m.name">{{ m.name }} · {{ m.type }}</option>
            </select>
            <button class="btn btn-secondary btn-sm" :disabled="!selectedMw || mwBusy" @click="attachMiddleware">
              <span v-if="mwBusy" class="spinner spinner-sm"></span>
              <span v-else>{{ $t('routes.attach') }}</span>
            </button>
          </div>
          <i18n-t v-if="ws.canEdit && !allMiddlewares.length" keypath="routes.noMiddlewaresHint" tag="p" class="text-muted text-sm mw-empty-hint"><template #link><a href="#" @click.prevent="router.push('/middlewares')">{{ $t('routes.createOne') }}</a></template></i18n-t>
        </div>
      </div>

      <div v-if="hosts.length" class="card mb-4">
        <div class="card-header"><h2>DNS</h2></div>
        <div class="card-body">
          <p class="text-muted text-sm" style="margin-top: 0">{{ $t('routes.dnsHint') }}</p>
          <div v-if="dnsRecords.length" class="dns-table">
            <div class="dns-head">
              <span>{{ $t('routes.type') }}</span><span>{{ $t('apps.form.name') }}</span><span>{{ $t('routes.value') }}</span><span></span>
            </div>
            <div v-for="r in dnsRecords" :key="`${r.name}-${r.type}`" class="dns-row">
              <span class="badge badge-neutral">{{ r.type }}</span>
              <span class="mono">{{ r.name }}</span>
              <span class="mono">{{ r.value }}</span>
              <button class="btn-icon btn-icon-muted" :title="$t('routes.copyValue')" :aria-label="$t('routes.copyValue')" @click="copy(r.value)"><span class="mdi mdi-content-copy"></span></button>
            </div>
          </div>
          <div v-else class="dns-empty">
            <span class="mdi mdi-alert-outline"></span>
            <i18n-t keypath="routes.noPublicAddressHint" tag="span"><template #field><strong>{{ $t('routes.publicIp') }}</strong></template></i18n-t>
          </div>
        </div>
      </div>

      <div class="card">
        <div class="card-header"><h2>{{ $t('routes.backends') }}</h2></div>
        <div class="card-body">
          <div class="backend-row">
            <span class="badge badge-success badge-dot">{{ $t('routes.stable') }}</span>
            <span class="mono backend-ep">{{ stableEndpoint }}</span>
            <span class="weight-pill">{{ stableWeight }}%</span>
          </div>
          <div v-if="canaryActive" class="backend-row">
            <span class="badge badge-warning badge-dot">{{ $t('routes.canary') }}</span>
            <span class="mono backend-ep">{{ canaryEndpoint }}</span>
            <span class="weight-pill">{{ canaryWeight }}%</span>
          </div>
          <div class="split-bar">
            <div class="split-stable" :style="{ width: stableWeight + '%' }"></div>
            <div v-if="canaryActive" class="split-canary" :style="{ width: canaryWeight + '%' }"></div>
          </div>
          <i18n-t v-if="canaryActive" keypath="routes.canaryHint" tag="p" class="text-muted text-sm mt-4"><template #tab><strong>{{ $t('routes.deployments') }}</strong></template></i18n-t>
          <p v-else class="text-muted text-sm mt-4">{{ $t('routes.backendsHint') }}</p>
        </div>
      </div>
    </div>

    <RouteFlow v-else-if="tab === 'flow' && currentWorkspaceId" :ws-id="currentWorkspaceId" :route-id="item.id" :revision="flowRevision" @open-settings="tab = 'settings'" />

    <!-- Settings -->
    <div v-else-if="tab === 'settings'">
      <div class="card mb-4">
        <div class="card-header"><h2>{{ $t('routes.maintenanceTitle') }}</h2></div>
        <div class="card-body detail-list">
          <div class="mt-state" :class="maintenanceOn ? 'is-parked' : 'is-live'">
            <span class="mdi" :class="maintenanceOn ? 'mdi-pause-octagon-outline' : 'mdi-check-circle-outline'"></span>
            <div class="mt-state-copy">
              <div class="cell-title">{{ maintenanceOn ? $t('routes.inMaintenance') : $t('routes.servingNormally') }}</div>
              <div class="text-muted text-sm">
                <i18n-t v-if="maintenanceOn" keypath="routes.maintenanceOnHint" tag="span"><template #status><strong>{{ effectiveStatus }}</strong></template></i18n-t>
                <template v-else>{{ $t('routes.maintenanceOffHint') }}</template>
              </div>
            </div>
            <button
              class="btn btn-sm"
              :class="maintenanceOn ? 'btn-secondary' : 'btn-warning'"
              :disabled="!ws.canEdit || mtBusy"
              @click="saveMaintenance(!maintenanceOn)"
            >
              {{ mtBusy ? $t('action.saving') : maintenanceOn ? $t('routes.resumeTraffic') : $t('routes.startMaintenance') }}
            </button>
          </div>

          <div class="mt-response">
            <div class="mt-response-head">
              <div class="cell-title">{{ $t('routes.responseWhileParked') }}</div>
              <div class="text-muted text-sm">
                {{ $t('routes.gatewayDefaultHint', { status: GATEWAY_DEFAULT_STATUS }) }}
              </div>
            </div>

            <div class="mt-fields">
              <label class="mt-field mt-field-status">
                <span class="form-label">{{ $t('routes.statusCode') }}</span>
                <input
                  v-model.number="mtStatus"
                  type="number"
                  class="form-input"
                  :class="{ 'is-invalid': statusInvalid }"
                  min="400"
                  max="599"
                  :placeholder="String(GATEWAY_DEFAULT_STATUS)"
                  :disabled="!ws.canEdit"
                />
                <span v-if="statusInvalid" class="form-error">{{ $t('routes.statusCodeHint') }}</span>
                <span v-else class="form-hint">{{ $t('routes.4xxOr5xx') }}</span>
              </label>

              <label class="mt-field mt-field-message">
                <span class="form-label">{{ $t('routes.message') }} <span v-if="messageIsJson && mtMessage.trim()" class="badge badge-info mt-json-badge">{{ $t('routes.validJson') }}</span>
                </span>
                <textarea
                  v-model="mtMessage"
                  class="form-input mt-message"
                  rows="4"
                  maxlength="1024"
                  spellcheck="false"
                  :placeholder="$t('routes.backAt1400Utc')"
                  :disabled="!ws.canEdit"
                ></textarea>
                <span class="form-hint">{{ $t('routes.messageHint', { count: mtMessage.length, max: 1024 }) }}</span>
              </label>

              <div class="mt-field mt-field-html">
                <div class="mt-html-head">
                  <label class="form-label" for="mt-html">{{ $t('routes.htmlPage') }} <span class="text-muted text-sm">{{ $t('routes.optional') }}</span></label>
                  <button v-if="!hasHtml && ws.canEdit" type="button" class="btn btn-ghost btn-sm" @click="insertTemplate">
                    <span class="mdi mdi-file-document-edit-outline"></span> {{ $t('routes.htmlStartFromTemplate') }}
                  </button>
                  <button v-else-if="ws.canEdit" type="button" class="btn btn-ghost btn-sm" @click="mtHtml = ''">
                    <span class="mdi mdi-close"></span> {{ $t('routes.htmlRemove') }}
                  </button>
                </div>
                <textarea
                  id="mt-html"
                  v-model="mtHtml"
                  class="form-input mt-message"
                  :class="{ 'is-invalid': htmlTooLarge }"
                  :rows="hasHtml ? 12 : 3"
                  spellcheck="false"
                  placeholder="<!doctype html>…"
                  :disabled="!ws.canEdit"
                ></textarea>
                <span v-if="htmlTooLarge" class="form-error">{{ $t('routes.htmlTooLarge') }}</span>
                <span v-else class="form-hint">{{ $t('routes.htmlHint', { size: (htmlSize / 1024).toFixed(1) }) }}</span>
              </div>
            </div>

            <div class="mt-preview">
              <div class="mt-preview-head">
                <span class="form-label" style="margin: 0">{{ $t('routes.whatTheCallerGets') }}</span>
                <div class="mt-preview-tabs">
                  <button
                    v-for="f in [
                      { key: 'text', label: $t('routes.previewBrowser') },
                      { key: 'json', label: 'JSON' },
                      { key: 'xml', label: 'XML' },
                    ]"
                    :key="f.key"
                    type="button"
                    class="mt-preview-tab"
                    :class="{ active: previewAs === f.key }"
                    @click="previewAs = f.key as 'text' | 'json' | 'xml'"
                  >
                    {{ f.label }}
                  </button>
                </div>
              </div>
              <template v-if="previewAs === 'text' && hasHtml">
                <div class="mt-preview-page-head">
                  <code>{{ previewStatusLine }} · Content-Type: {{ previewContentType }}</code>
                  <button type="button" class="btn btn-ghost btn-sm" @click="htmlSource = !htmlSource">
                    <span class="mdi" :class="htmlSource ? 'mdi-eye-outline' : 'mdi-code-tags'"></span>
                    {{ htmlSource ? $t('routes.htmlShowPage') : $t('routes.htmlShowSource') }}
                  </button>
                </div>
                <pre v-if="htmlSource" class="mt-preview-body mt-preview-source"><code>{{ mtHtml.trim() }}</code></pre>
                <!-- Empty sandbox: no scripts and an opaque origin, so the page can't reach the console. -->
                <iframe v-else class="mt-preview-frame" sandbox="" referrerpolicy="no-referrer" :srcdoc="mtHtml" :title="$t('routes.htmlPreviewTitle')"></iframe>
              </template>
              <pre v-else class="mt-preview-body"><code>{{ previewStatusLine }}
Content-Type: {{ previewContentType }}

{{ previewBody }}</code></pre>
              <p class="text-muted text-sm mt-preview-note">
                <template v-if="previewAs === 'text' && hasHtml">{{ $t('routes.htmlPreviewHint') }}</template>
                <i18n-t v-else-if="previewAs === 'text'" keypath="routes.previewTextHint" tag="span"><template #header><code>Accept</code></template></i18n-t>
                <template v-else-if="previewAs === 'json'">
                  <template v-if="messageIsJson">{{ $t('routes.messageIsJson') }}</template>
                  <template v-else>{{ $t('routes.messageNotJson') }}</template>
                </template>
                <template v-else>{{ $t('routes.messageXmlHint') }}</template>
              </p>
            </div>

            <div class="mt-actions">
              <button
                v-if="mtDirty"
                class="btn btn-secondary btn-sm"
                :disabled="mtBusy"
                @click="syncMaintenanceForm(item)"
              >{{ $t('routes.discard') }}</button>
              <button
                class="btn btn-primary btn-sm"
                :disabled="!ws.canEdit || mtBusy || !mtDirty || statusInvalid || htmlTooLarge"
                @click="saveMaintenance(maintenanceOn, false)"
              >
                {{ mtBusy ? $t('action.saving') : mtDirty ? $t('routes.saveResponse') : $t('routes.savedState') }}
              </button>
            </div>
          </div>
        </div>
      </div>

      <div class="card mb-4">
        <div class="card-header"><h2>{{ $t('routes.gatewaySecurity') }}</h2></div>
        <div class="card-body detail-list">
          <div class="detail-row">
            <span>
              <div class="cell-title">{{ $t('routes.exploitProtection') }}</div>
              <div class="text-muted text-sm">{{ $t('routes.exploitProtectionHint') }}</div>
            </span>
            <button
              class="btn btn-secondary btn-sm"
              :disabled="!ws.canEdit || secBusy"
              @click="setSecurity({ exploit_protection: item.exploit_protection !== true })"
            >
              {{ item.exploit_protection === true ? $t('action.disable') : $t('routes.enable') }}
            </button>
          </div>
        </div>
      </div>

      <!-- Generated external-access routes are managed by the platform; read-only here. -->
      <div v-if="item.generated" class="card">
        <div class="card-header"><h2>{{ $t('routes.settings') }}</h2></div>
        <div class="card-body">
          <div class="managed-note">
            <span class="mdi mdi-lock-outline"></span>
            <div>
              <div class="cell-title">{{ $t('routes.autoGeneratedManaged') }}</div>
              <i18n-t keypath="routes.generatedRouteHint" tag="div" class="text-muted text-sm"><template #card><strong>{{ $t('routes.externalAccess') }}</strong></template></i18n-t>
            </div>
          </div>
        </div>
      </div>
      <div v-else class="card">
        <div class="card-header"><h2>{{ $t('routes.settings') }}</h2></div>
        <div class="card-body detail-list">
          <div class="detail-row">
            <span>
              <div class="cell-title">{{ item.enabled ? $t('notify.routeDetail.enabled') : $t('notify.routeDetail.disabled') }}</div>
              <div class="text-muted text-sm">{{ $t('routes.disableHint') }}</div>
            </span>
            <button class="btn btn-secondary btn-sm" :disabled="!ws.canEdit" @click="toggleEnabled">
              {{ item.enabled ? $t('action.disable') : $t('routes.enable') }}
            </button>
          </div>
          <div class="detail-row">
            <span>
              <div class="cell-title">{{ $t('routes.editRoute') }}</div>
              <div class="text-muted text-sm">{{ $t('routes.editHint') }}</div>
            </span>
            <button class="btn btn-secondary btn-sm" @click="router.push('/routes')">{{ $t('routes.openEditor') }}</button>
          </div>
          <div class="detail-row">
            <span>
              <div class="cell-title" style="color: var(--danger-600)">{{ $t('confirm.title.deleteRoute') }}</div>
              <div class="text-muted text-sm">{{ $t('routes.deleteHint') }}</div>
            </span>
            <button class="btn btn-danger btn-sm" :disabled="!ws.canEdit" @click="showDelete = true">{{ $t('action.delete') }}</button>
          </div>
        </div>
      </div>
    </div>

    <ConfirmDialog
      :open="showDelete"
      :title="$t('confirm.title.deleteRoute')"
      :message="$t('confirm.message.routeDetail.deleteRouteNameIts', { name: item?.name })"
      :confirm-label="$t('action.delete')"
      variant="danger"
      :busy="deleting"
      @confirm="removeRoute"
      @cancel="showDelete = false"
    />
  </div>

  <div v-else class="card"><div class="card-body"><span class="spinner"></span></div></div>
</template>

<style scoped>
.back-link { display: block; background: none; border: 0; padding: 0; font-size: 12px; color: var(--text-muted); cursor: pointer; }
.back-link:hover { color: var(--primary-500); text-decoration: underline; }
.badge-link { border: 0; cursor: pointer; font: inherit; }
.badge-link:hover { filter: brightness(0.95); }
.managed-note { display: flex; align-items: flex-start; gap: 10px; font-size: 13px; }
.managed-note .mdi { font-size: 20px; color: var(--text-muted); flex-shrink: 0; }
.title-group { display: flex; align-items: center; gap: 12px; }
.title-group h1 { margin: 0; line-height: 1.2; }
.mono { font-family: monospace; font-size: 13px; }
.text-muted { color: var(--text-muted); }
.detail-list { display: flex; flex-direction: column; }
.detail-row { display: flex; justify-content: space-between; align-items: center; gap: 16px; padding: 12px 0; border-bottom: 1px solid var(--border-primary); font-size: 13px; }
.detail-row:last-child { border-bottom: none; }
.host-links { display: flex; flex-wrap: wrap; gap: 4px 12px; justify-content: flex-end; }
.host-link { color: var(--primary-600); text-decoration: none; display: inline-flex; align-items: center; gap: 3px; }
.host-link:hover { text-decoration: underline; }
.host-link .mdi { font-size: 13px; opacity: .7; }
.detail-key { color: var(--text-muted); }

.mw-chain { list-style: none; margin: 0 0 12px; padding: 0; display: flex; flex-direction: column; gap: 6px; }
.mw-chain-item { display: flex; align-items: center; gap: 10px; padding: 8px 10px; border: 1px solid var(--border-primary); border-radius: 8px; background: var(--bg-secondary); }
.mw-pos { display: inline-flex; align-items: center; justify-content: center; width: 22px; height: 22px; border-radius: 50%; background: var(--bg-tertiary); color: var(--text-muted); font-size: 12px; font-weight: 600; flex-shrink: 0; }
.mw-name { font-size: 13px; font-weight: 500; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.mw-type { font-size: 10px; }
.mw-move { margin-left: auto; display: flex; align-items: center; gap: 2px; flex-shrink: 0; }
.mw-empty { margin: 0 0 12px; }
.mw-order-hint { display: flex; align-items: flex-start; gap: 6px; margin: 0 0 12px; }
.mw-chain-actions { display: flex; justify-content: flex-end; gap: 8px; margin-bottom: 14px; }
.mw-chips { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 14px; }
.mw-chip { display: inline-flex; align-items: center; gap: 4px; padding: 3px 4px 3px 10px; font-size: 13px; border-radius: 14px; background: var(--bg-tertiary); border: 1px solid var(--border-primary); }
.mw-chip-x { display: inline-flex; align-items: center; justify-content: center; width: 18px; height: 18px; border: none; border-radius: 50%; background: transparent; color: var(--text-muted); cursor: pointer; padding: 0; }
.mw-chip-x:hover:not(:disabled) { background: var(--danger-100, rgba(239,68,68,.12)); color: var(--danger-600); }
.mw-chip-x:disabled { opacity: .5; cursor: default; }
.mw-chip-x .mdi { font-size: 14px; }
.mw-attach { display: flex; gap: 8px; align-items: center; }
.mw-select { flex: 1; max-width: 360px; }
.mw-empty-hint { margin-bottom: 0; }
.spinner-sm { width: 14px; height: 14px; }

.backend-row { display: flex; align-items: center; gap: 12px; padding: 8px 0; }
.backend-ep { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.weight-pill { font-weight: 600; font-size: 13px; min-width: 44px; text-align: right; }

.split-bar { display: flex; height: 14px; border-radius: 7px; overflow: hidden; background: var(--bg-tertiary); margin-top: 12px; }
.split-bar.lg { height: 30px; border-radius: 8px; }
.split-stable { background: var(--success-500, #22c55e); display: flex; align-items: center; justify-content: center; color: #fff; font-size: 11px; font-weight: 600; transition: width 250ms ease; }
.split-canary { background: var(--warning-500, #f59e0b); display: flex; align-items: center; justify-content: center; color: #fff; font-size: 11px; font-weight: 600; transition: width 250ms ease; }

.dns-table { display: flex; flex-direction: column; }
.dns-head, .dns-row { display: grid; grid-template-columns: 80px 1fr 1fr 36px; align-items: center; gap: 12px; padding: 8px 0; }
.dns-head { color: var(--text-muted); font-size: 12px; text-transform: uppercase; letter-spacing: 0.04em; border-bottom: 1px solid var(--border-primary); }
.dns-row { border-bottom: 1px solid var(--border-primary); }
.dns-row:last-child { border-bottom: none; }
.dns-row .mono { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.mt-state { display: flex; align-items: flex-start; gap: 12px; padding: 14px 16px; border-radius: 10px; border: 1px solid var(--border-primary); }
.mt-state .mdi { font-size: 22px; line-height: 1; margin-top: 2px; }
.mt-state-copy { flex: 1; min-width: 0; }
.mt-state.is-live { background: var(--bg-secondary); }
.mt-state.is-live .mdi { color: var(--success-500, #22c55e); }
.mt-state.is-parked { background: color-mix(in srgb, var(--warning-500, #f59e0b) 10%, transparent); border-color: color-mix(in srgb, var(--warning-500, #f59e0b) 35%, transparent); }
.mt-state.is-parked .mdi { color: var(--warning-500, #f59e0b); }

.mt-response { margin-top: 16px; }
.mt-response-head { margin-bottom: 12px; }
.mt-fields { display: flex; gap: 16px; flex-wrap: wrap; }
.mt-field { display: flex; flex-direction: column; gap: 6px; }
.mt-field-status { width: 120px; }
.mt-field-message { flex: 1; min-width: 260px; }
.mt-field .form-label { display: flex; align-items: center; gap: 8px; margin: 0; }
.mt-json-badge { font-size: 10px; }
.mt-field-html { flex-basis: 100%; }
.mt-html-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.mt-preview-page-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 6px; font-size: 12px; color: var(--text-muted); }
.mt-preview-frame { display: block; width: 100%; height: 460px; border: 1px solid var(--border-primary); border-radius: 8px; background: #fff; }
.mt-preview-source { max-height: 460px; overflow: auto; }
.mt-message { font-family: var(--font-mono, monospace); font-size: 12px; resize: vertical; }
.form-input.is-invalid { border-color: var(--danger-500, #ef4444); }

.mt-preview { margin-top: 16px; }
.mt-preview-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 6px; }
.mt-preview-tabs { display: flex; gap: 2px; padding: 2px; background: var(--bg-tertiary); border-radius: 8px; }
.mt-preview-tab { border: none; background: transparent; color: var(--text-muted); font-size: 12px; padding: 4px 10px; border-radius: 6px; cursor: pointer; }
.mt-preview-tab.active { background: var(--bg-primary); color: var(--text-primary); font-weight: 600; }
.mt-preview-body { margin: 0; padding: 12px 14px; background: var(--bg-tertiary); border: 1px solid var(--border-primary); border-radius: 8px; font-size: 12px; line-height: 1.55; overflow-x: auto; white-space: pre-wrap; word-break: break-word; }
.mt-preview-note { margin: 6px 0 0; }

.mt-actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: 16px; }

.dns-empty { display: flex; align-items: center; gap: 8px; font-size: 13px; color: var(--text-muted); padding: 10px 12px; border: 1px dashed var(--border-primary); border-radius: 8px; }
</style>
