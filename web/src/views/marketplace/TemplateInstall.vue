<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { onMounted, onUnmounted, ref, computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useWorkspaceStore } from '@/stores/workspace'
import { useNotificationStore } from '@/stores/notification'
import { marketplaceApi } from '@/api/marketplace'
import type { CatalogEntry, TemplateManifest, ManifestDatabase, InstallJob, TemplateInstallView, UpgradePlan } from '@/api/marketplace'
import { apiErrorMessage } from '@/api/client'
import { displayFor, resourceName } from '@/utils/installNames'
import type { DatabaseInstance } from '@/api/types'
import AppModal from '@/components/AppModal.vue'
import TemplateSecretField from '@/components/TemplateSecretField.vue'
import { secretApi } from '@/api/secrets'
import { activeParts } from '@/utils/templateConditions'
import LocationPicker from '@/components/LocationPicker.vue'
import { submitTemplateURL } from '@/utils/marketplaceSubmit'
import { copyText } from '@/utils/clipboard'

const route = useRoute()
const { t, locale } = useI18n()
const router = useRouter()
const ws = useWorkspaceStore()
const notify = useNotificationStore()

const slug = computed(() => String(route.params.slug))
const version = computed(() => (route.query.version ? String(route.query.version) : ''))

const loading = ref(false)
const installing = ref(false)
const entry = ref<CatalogEntry | null>(null)
const manifest = ref<TemplateManifest | null>(null)
const instances = ref<DatabaseInstance[]>([])

// Each placement value is a select token: 'auto' | 'dedicated' | '<instanceId>'.
const form = ref<{ name: string; inputs: Record<string, string>; placement: Record<string, string>; location: string }>({
  name: '',
  inputs: {},
  placement: {},
  location: '',
})
// Values of secret inputs whose secret is created just before the install, keyed by input.
const newSecrets = ref<Record<string, string | null>>({})
const SECRET_NAME = /^[A-Za-z][A-Za-z0-9_-]{0,62}$/

async function createPendingSecrets(inputs: Record<string, string>, pending: Record<string, string | null>) {
  if (!ws.currentWorkspaceId) return
  for (const [key, value] of Object.entries(pending)) {
    if (!value) continue
    await secretApi.create(ws.currentWorkspaceId, { name: inputs[key], value })
    // Created once: a retry after a failed install references it instead.
    pending[key] = null
  }
}

function secretAnswerError(name: string, value: string | null | undefined, label: string): string {
  if (!name) return t('notify.templateInstall.isRequired', { key: label })
  if (!SECRET_NAME.test(name)) return t('templateSecret.invalidName', { name })
  return value === '' ? t('templateSecret.valueRequired', { name }) : ''
}

// Engines without logical databases always get their own instance; mirrors models.EngineSupportsLogicalDatabases.
const DEDICATED_ONLY: Record<string, string> = { redis: 'Redis', libsql: 'libSQL' }

function dedicatedOnly(db: ManifestDatabase): boolean {
  return db.engine in DEDICATED_ONLY
}

// The user can still switch to Automatic or an existing instance.
function defaultPlacement(db: ManifestDatabase): string {
  if (dedicatedOnly(db) || db.placement === 'dedicated') return 'dedicated'
  if (db.placement === 'shared') {
    const existing = instancesFor(db.engine)
    return existing.length ? String(existing[0].id) : 'auto'
  }
  return 'auto'
}

function argsLabel(args?: string[]): string {
  return args?.length ? JSON.stringify(args) : t('marketplace.imageDefault')
}

function isMdi(icon?: string) {
  return !!icon && icon.startsWith('mdi-')
}
function fallbackIcon() {
  return entry.value?.db_only ? 'mdi-database-outline' : 'mdi-cube-outline'
}
function instancesFor(engine: string): DatabaseInstance[] {
  return instances.value.filter((i) => i.engine === engine && i.status === 'running')
}
function setBool(key: string, e: Event) {
  form.value.inputs[key] = (e.target as HTMLInputElement).checked ? 'true' : 'false'
}

async function loadDetail() {
  if (!ws.currentWorkspaceId) return
  loading.value = true
  try {
    const detail = (await marketplaceApi.template(ws.currentWorkspaceId, slug.value, version.value)).data.data
    entry.value = detail?.entry ?? null
    manifest.value = detail?.manifest ?? null
    // Seed the form, preserving any answers the user already typed.
    if (!form.value.name) form.value.name = entry.value?.display_name ?? ''
    for (const inp of manifest.value?.inputs ?? []) {
      if (form.value.inputs[inp.key] === undefined)
        form.value.inputs[inp.key] = inp.type === 'secret' ? '' : inp.default ?? (inp.type === 'bool' ? 'false' : '')
    }
    for (const db of manifest.value?.databases ?? []) {
      if (form.value.placement[db.name] === undefined) form.value.placement[db.name] = defaultPlacement(db)
    }
  } catch (e) {
    notify.apiError(e)
  } finally {
    loading.value = false
  }
}

// ---- installs of this template (provenance + upgrade) ----
const installs = ref<TemplateInstallView[]>([])

async function loadInstalls() {
  if (!ws.currentWorkspaceId) return
  try {
    installs.value = (await marketplaceApi.installs(ws.currentWorkspaceId)).data.data ?? []
  } catch {
    installs.value = []
  }
}

// Matched by slug, the stable template identity; install ids are workspace-local and mutable.
const templateInstalls = computed(() => installs.value.filter((i) => i.template_name === slug.value))
// The applications those installs created, for the left-side card.
const appsUsing = computed(() => templateInstalls.value.flatMap((i) => i.apps ?? []))
// First install with a newer template version available — the upgrade target.
const upgradableInstall = computed(() => templateInstalls.value.find((i) => i.update_available) ?? null)

// ---- upgrade flow (preview the plan, then apply) ----
const upgradeTarget = ref<TemplateInstallView | null>(null)
const upgradePlan = ref<UpgradePlan | null>(null)
const upgradePlanErr = ref('')
const upgradeInputs = ref<Record<string, string>>({})
const upgrading = ref(false)

async function openUpgrade(i: TemplateInstallView) {
  if (!ws.currentWorkspaceId) return
  upgradeTarget.value = i
  upgradePlan.value = null
  upgradePlanErr.value = ''
  upgradeInputs.value = {}
  upgradeNewSecrets.value = {}
  try {
    upgradePlan.value = (await marketplaceApi.upgradePlan(ws.currentWorkspaceId, i.id)).data.data
    for (const inp of upgradePlan.value.new_inputs ?? []) upgradeInputs.value[inp.key] = inp.type === 'secret' ? '' : inp.default ?? ''
  } catch (e) {
    upgradePlanErr.value = apiErrorMessage(e, t('marketplace.err.upgradePlan'))
  }
}

const upgradeNewSecrets = ref<Record<string, string | null>>({})
const upgradeMissingInput = computed(() =>
  (upgradePlan.value?.new_inputs ?? []).some((inp) =>
    inp.type === 'secret'
      ? (inp.required || !!upgradeInputs.value[inp.key]) && !!secretAnswerError(upgradeInputs.value[inp.key] ?? '', upgradeNewSecrets.value[inp.key], inp.key)
      : inp.required && !upgradeInputs.value[inp.key]?.trim(),
  ),
)

async function confirmUpgrade() {
  const i = upgradeTarget.value
  if (!i || !ws.currentWorkspaceId || !upgradePlan.value) return
  upgrading.value = true
  try {
    await createPendingSecrets(upgradeInputs.value, upgradeNewSecrets.value)
    const res = (await marketplaceApi.upgrade(ws.currentWorkspaceId, i.id, upgradePlan.value.to_version, upgradeInputs.value)).data.data
    const bumped = res.apps_bumped?.length ?? 0
    const warnings = res.warnings?.length ?? 0
    const parts = [t('notify.templateInstall.upgraded', { name: i.template_display_name, version: res.to_version })]
    if (bumped) parts.push(t('notify.templateInstall.appsRedeployed', bumped))
    if (res.configs_updated?.length) parts.push(t('notify.templateInstall.configsUpdated', res.configs_updated.length))
    if (warnings) parts.push(t('notify.templateInstall.needManualReview', warnings))
    notify.success(parts.join(' · '))
    upgradeTarget.value = null
    await Promise.all([loadInstalls(), loadDetail()])
  } catch (e) {
    notify.apiError(e)
  } finally {
    upgrading.value = false
  }
}

function selectVersion(v: string) {
  router.replace({ query: { ...route.query, version: v } }) // triggers the watcher
}
function onVersionChange(e: Event) {
  selectVersion((e.target as HTMLSelectElement).value)
}

watch(version, loadDetail)

// Only instances in the chosen location can be reused or pinned: private networks don't span locations.
async function loadInstances() {
  if (!ws.currentWorkspaceId) return
  try {
    instances.value = (await marketplaceApi.databases(ws.currentWorkspaceId, form.value.location)).data.data ?? []
  } catch {
    instances.value = []
  }
  for (const db of manifest.value?.databases ?? []) {
    const v = form.value.placement[db.name]
    if (v && v !== 'auto' && v !== 'dedicated' && !instances.value.some((i) => String(i.id) === v)) {
      form.value.placement[db.name] = defaultPlacement(db)
    }
  }
}
watch(() => form.value.location, loadInstances)

onMounted(async () => {
  // Instances load first so placement defaults can pre-select an existing one.
  await loadInstances()
  await Promise.all([loadDetail(), loadInstalls()])
  // Used by the app detail "Upgrade via Marketplace" action and the Installed tab; no-op when nothing is newer.
  if (route.query.upgrade !== undefined && upgradableInstall.value) {
    openUpgrade(upgradableInstall.value)
  }
})

const confirmOpen = ref(false)

// The server validates authoritatively on install.
function review() {
  if (!entry.value) return
  for (const inp of manifest.value?.inputs ?? []) {
    if (inp.type === 'secret' && (inp.required || form.value.inputs[inp.key])) {
      const msg = secretAnswerError(form.value.inputs[inp.key] ?? '', newSecrets.value[inp.key], inp.label || inp.key)
      if (msg) {
        notify.error(msg)
        return
      }
      continue
    }
    if (inp.required && !inp.generate && !form.value.inputs[inp.key]) {
      notify.error(t('notify.templateInstall.isRequired', { key: inp.label || inp.key }))
      return
    }
  }
  confirmOpen.value = true
}

// sizeOf describes the size a template gives a database, or '' when it names none.
function sizeOf(db: ManifestDatabase): string {
  const set = (v?: string | number) => !!v && !`${v} `.startsWith('0 ')
  const memory = set(db.resources?.memory) ? db.resources?.memory : ''
  const cpu = set(db.resources?.cpu) ? db.resources?.cpu : ''
  if (memory && cpu) return t('marketplace.size.both', { memory, cpu })
  if (memory) return t('marketplace.size.memory', { memory })
  return cpu ? t('marketplace.size.cpu', { cpu }) : ''
}

// pickedInstance returns the instance a placement token points at, if any.
function pickedInstance(db: ManifestDatabase): DatabaseInstance | undefined {
  const v = form.value.placement[db.name]
  if (v === 'auto' || v === 'dedicated' || !v) return undefined
  return instances.value.find((i) => String(i.id) === v)
}

// Must match the backend's reuse-or-create rule.
function placementLabel(db: ManifestDatabase): string {
  const v = form.value.placement[db.name]
  if (v === 'dedicated') return t('marketplace.newDedicatedInstance')
  const inst = pickedInstance(db)
  if (inst) return t('marketplace.placement.useExisting', { name: inst.name })
  if (sizeOf(db)) return t('marketplace.placement.autoNewSized', { size: sizeOf(db) })
  const existing = instancesFor(db.engine)
  return existing.length ? t('marketplace.placement.autoReuse', { name: existing[0].name }) : t('marketplace.placement.autoNew')
}

function placementHint(db: ManifestDatabase): string {
  const size = sizeOf(db) ? ' ' + t('marketplace.placement.templateSize', { size: sizeOf(db) }) : ''
  if (dedicatedOnly(db)) return t('marketplace.placement.alwaysDedicated', { engine: DEDICATED_ONLY[db.engine] }) + size
  const v = form.value.placement[db.name]
  if (v === 'dedicated') return t('marketplace.placement.hintDedicated') + size
  const inst = pickedInstance(db)
  if (inst) return t('marketplace.placement.hintExisting', { name: inst.name })
  if (size) return t('marketplace.placement.hintAutoSized', { engine: db.engine }) + size
  const existing = instancesFor(db.engine)
  return existing.length
    ? '♻ ' + t('marketplace.placement.hintAutoReuse', { name: existing[0].name })
    : t('marketplace.placement.hintAutoNew', { engine: db.engine })
}

// Shows resolved names (see @/utils/installNames), which depend on the Name field.

// The label the install is named after: what the user typed, else the template's.
const installLabel = computed(() => (form.value.name || entry.value?.display_name || '').trim())

interface Provision {
  icon: string
  kind: string
  group: 'app' | 'database' | 'volume' | 'config' | 'job'
  name: string // as it will appear in the workspace
  sub?: string // short qualifier for the sidebar
  detail?: string // fuller wording for the confirmation dialog
  off?: boolean // skipped by the current answers
}

// shortPlacement is placementLabel in a few words, for the sidebar row.
function shortPlacement(db: ManifestDatabase): string {
  const inst = pickedInstance(db)
  if (inst) return t('marketplace.placement.shortIn', { name: inst.name })
  if (form.value.placement[db.name] === 'dedicated' || sizeOf(db)) return t('marketplace.placement.shortDedicated')
  const existing = instancesFor(db.engine)
  return existing.length ? t('marketplace.placement.shortReuses', { name: existing[0].name }) : t('marketplace.placement.shortNew')
}

function jobTrigger(schedule?: string, runPolicy?: string): string {
  if (schedule) return `${schedule} (UTC)`
  return runPolicy === 'beforeRelease' ? t('marketplace.beforeEachRelease') : t('marketplace.afterEachRelease')
}

const provisions = computed<Provision[]>(() => {
  const label = installLabel.value
  const m = manifest.value
  const out: Provision[] = []
  if (!m) return out

  const live = activeParts(m, form.value.inputs)
  const apps = m.applications ?? []
  for (const a of apps) {
    out.push({
      off: !live.apps.has(a.name),
      icon: 'mdi-cube-outline',
      kind: t('marketplace.kind.app'),
      group: 'app',
      name: displayFor(label, a.name, apps.length),
      sub: `${a.image}${a.tag ? ':' + a.tag : ''}`,
    })
  }

  const dbs = m.databases ?? []
  for (const d of dbs) {
    out.push({
      off: !live.databases.has(d.name),
      icon: 'mdi-database-outline',
      kind: t('marketplace.kind.database', { engine: d.engine }),
      group: 'database',
      name: displayFor(label, d.name, dbs.length),
      sub: shortPlacement(d),

      detail: placementLabel(d),
    })
  }

  for (const v of m.volumes ?? []) {
    out.push({
      off: !live.volumes.has(v.name),
      icon: 'mdi-harddisk',
      kind: t('marketplace.kind.volume'),
      group: 'volume',
      name: `${label} ${v.name}`,
      sub: resourceName(label, v.name),
    })
  }

  for (const c of m.configs ?? []) {
    const files = Object.keys(c.files ?? {}).length
    out.push({
      off: !live.configs.has(c.name),
      icon: 'mdi-file-document-outline',
      kind: t('marketplace.kind.config'),
      group: 'config',
      name: resourceName(label, c.name),
      sub: t('marketplace.fileCount', files),
    })
  }

  for (const j of m.jobs ?? []) {
    out.push({
      off: !live.jobs.has(j.name),
      icon: j.schedule ? 'mdi-clock-outline' : 'mdi-play-circle-outline',
      kind: t('marketplace.kind.job'),
      group: 'job',
      name: resourceName(label, j.name),
      sub: t('marketplace.jobRunsIn', { when: jobTrigger(j.schedule, j.runPolicy), app: j.app }),
    })
  }
  return out
})

const reviewGroups = computed<Record<string, Provision[]>>(() => {
  const plural: Record<Provision['group'], string> = {
    app: t('marketplace.applications'),
    database: t('nav.data.databases'),
    volume: t('volumes.volumes'),
    config: t('nav.sources.configs'),
    job: t('nav.deploy.jobs'),
  }
  const out: Record<string, Provision[]> = {}
  for (const p of provisions.value) {
    if (p.off) continue
    const key = plural[p.group]
    ;(out[key] ??= []).push(p)
  }
  return out
})

// ---- custom-template edit / delete (custom source only) ----
const isCustom = computed(() => entry.value?.source === 'custom')

const isDeprecatedVersion = computed(() => !!entry.value?.deprecated_versions?.includes(version.value || entry.value.version))
const installBlocked = computed(() => !!entry.value?.deprecated || isDeprecatedVersion.value)

// The tab opens before the copy settles: a blocked popup is worse than a clipboard fallback.
async function submitToMarketplace() {
  if (!entry.value || !ws.currentWorkspaceId) return
  const tab = window.open('', '_blank')
  if (tab) tab.opener = null
  try {
    const raw = (await marketplaceApi.templateRaw(ws.currentWorkspaceId, entry.value.name, version.value || entry.value.version)).data.data
    const yaml = raw?.yaml ?? ''
    const { url, prefilled } = submitTemplateURL(yaml, entry.value.name)
    if (!prefilled) {
      await copyText(yaml)
      notify.info(t('marketplace.submitCopied'))
    }
    if (tab) tab.location.href = url
    else window.open(url, '_blank', 'noopener')
  } catch (e) {
    tab?.close()
    notify.apiError(e)
  }
}

const editOpen = ref(false)
const editYaml = ref('')
const editLoading = ref(false)
const saving = ref(false)

async function openEdit() {
  if (!entry.value || !ws.currentWorkspaceId) return
  editOpen.value = true
  editLoading.value = true
  editYaml.value = ''
  try {
    const raw = (await marketplaceApi.templateRaw(ws.currentWorkspaceId, entry.value.name, version.value || entry.value.version)).data.data
    editYaml.value = raw?.yaml ?? ''
  } catch (e) {
    notify.apiError(e)
    editOpen.value = false
  } finally {
    editLoading.value = false
  }
}

async function saveEdit() {
  if (!entry.value || !ws.currentWorkspaceId || !editYaml.value.trim()) return
  saving.value = true
  try {
    await marketplaceApi.updateTemplate(ws.currentWorkspaceId, entry.value.name, editYaml.value)
    notify.success(t('notify.templateInstall.updated'))
    editOpen.value = false
    await loadDetail() // refresh metadata / provisions / inputs
  } catch (e) {
    notify.apiError(e)
  } finally {
    saving.value = false
  }
}

const deleteOpen = ref(false)
const deleting = ref(false)

async function confirmDelete() {
  if (!entry.value || !ws.currentWorkspaceId) return
  deleting.value = true
  try {
    await marketplaceApi.deleteTemplate(ws.currentWorkspaceId, entry.value.name)
    notify.success(t('notify.templateInstall.deleted', { name: entry.value.display_name }))
    router.push({ name: 'marketplace' })
  } catch (e) {
    notify.apiError(e)
    deleting.value = false
  }
}

// Navigate only once the install job is live, rather than landing on an empty shell.
const installJob = ref<InstallJob | null>(null)
let jobES: EventSource | null = null

function stopJobStream() {
  jobES?.close()
  jobES = null
}

// Icon + state per stepper row.
function stepIcon(status: string): string {
  switch (status) {
    case 'done': return 'mdi-check-circle'
    case 'error': return 'mdi-alert-circle'
    case 'warning': return 'mdi-alert'
    case 'active': return 'mdi-loading mdi-spin'
    default: return 'mdi-circle-outline'
  }
}

async function install() {
  const e = entry.value
  if (!e || !ws.currentWorkspaceId) return
  installing.value = true
  try {
    await createPendingSecrets(form.value.inputs, newSecrets.value)
    // Decode each placement token into an instance pin or a mode override.
    const placements: Record<string, number> = {}
    const placement_modes: Record<string, string> = {}
    for (const [k, v] of Object.entries(form.value.placement)) {
      if (v === 'auto' || v === 'dedicated') placement_modes[k] = v
      else {
        const id = Number(v)
        if (id) placements[k] = id
      }
    }
    const job = (
      await marketplaceApi.startInstall(ws.currentWorkspaceId, {
        name: e.name,
        // Empty falls back to latest, which the backend resolves.
        version: version.value || e.version,
        display_name: form.value.name || undefined,
        inputs: form.value.inputs,
        placements,
        placement_modes,
        location: form.value.location || undefined,
      })
    ).data.data
    installJob.value = job // switches the modal to the progress view
    if (job.status !== 'running') onJobDone(job)
    else startJobStream(job.id)
  } catch (err) {
    notify.apiError(err)
    installing.value = false
    confirmOpen.value = false // return to the form so the user can adjust
  }
}

function startJobStream(id: string) {
  if (!ws.currentWorkspaceId) return
  stopJobStream()
  jobES = new EventSource(marketplaceApi.installJobEventsUrl(ws.currentWorkspaceId, id))
  jobES.onmessage = (ev) => {
    let msg: { type?: string; data?: InstallJob }
    try { msg = JSON.parse(ev.data) } catch { return } // ignore keep-alives
    if (msg.type === 'job' && msg.data) {
      installJob.value = msg.data
      if (msg.data.status !== 'running') {
        stopJobStream()
        onJobDone(msg.data)
      }
    }
  }
  // EventSource auto-reconnects and the server re-sends the current snapshot.
}

// The modal stays open on failure so the user can read the error and adjust the form.
function onJobDone(job: InstallJob) {
  if (job.status === 'succeeded') {
    notify.success(t('notify.templateInstall.installed', { name: form.value.name || entry.value?.display_name }))
    // With warnings the dialog stays open so they can be read; Continue then navigates.
    if (!job.warnings?.length) openInstalled(job)
  } else {
    installing.value = false
    notify.error(job.error || t('notify.templateInstall.installFailed'))
  }
}

function openInstalled(job: InstallJob) {
  const r = job.result
  if (r?.stack?.id) router.push({ name: 'stack-detail', params: { id: r.stack.id } })
  else if (r?.apps?.length === 1) router.push({ name: 'app-detail', params: { id: r.apps[0].id } })
  else router.push({ name: 'marketplace' })
}

// closeProgress dismisses the progress view after a failure, returning to the form.
function closeProgress() {
  stopJobStream()
  installJob.value = null
  installing.value = false
  confirmOpen.value = false
}

onUnmounted(stopJobStream)
</script>

<template>
  <div>
    <div class="page-header">
      <div class="header-left">
        <button class="btn-icon btn-icon-muted" :title="$t('marketplace.backToMarketplace')" :aria-label="$t('marketplace.backToMarketplace')" @click="router.push({ name: 'marketplace' })">
          <span class="mdi mdi-arrow-left"></span>
        </button>
        <h1>{{ entry ? entry.display_name : $t('marketplace.installTemplate') }}</h1>
      </div>
      <div v-if="entry && isCustom && ws.canEdit" class="header-actions">
        <button class="btn btn-ghost" @click="submitToMarketplace">
          <span class="mdi mdi-github"></span>{{ $t('marketplace.submitToMarketplace') }}</button>
        <button class="btn btn-secondary" @click="openEdit">
          <span class="mdi mdi-pencil-outline"></span>{{ $t('action.edit') }}</button>
        <button class="btn btn-danger" @click="deleteOpen = true">
          <span class="mdi mdi-delete-outline"></span>{{ $t('action.delete') }}</button>
      </div>
    </div>

    <div v-if="loading && !entry" class="loading-page"><span class="spinner"></span></div>

    <div v-else-if="!entry" class="card">
      <div class="empty-state">
        <span class="mdi mdi-help-circle-outline" style="font-size: 44px; color: var(--text-muted)"></span>
        <h3>{{ $t('marketplace.templateNotFound') }}</h3>
        <i18n-t keypath="marketplace.notFoundHint" tag="p"><template #link><a href="#" @click.prevent="router.push({ name: 'marketplace' })">{{ $t('marketplace.backToMarketplace') }}</a></template></i18n-t>
      </div>
    </div>

    <div v-else class="install-layout">
      <!-- Left column: what this installs + what's already installed -->
      <div class="install-side">
      <aside class="card info-card">
        <div class="card-body">
          <div class="info-head">
            <span class="template-icon">
              <img v-if="entry.icon && !isMdi(entry.icon)" :src="entry.icon" :alt="entry.display_name" />
              <span v-else class="mdi" :class="isMdi(entry.icon) ? entry.icon : fallbackIcon()"></span>
            </span>
            <div>
              <span class="badge" :class="{ 'badge-warning': entry.source === 'custom', 'badge-info': entry.source === 'community', 'badge-success': entry.source === 'official' }">
                {{ $t(`marketplace.source.${entry.source}`) }}
              </span>
              <span v-if="entry.verified" class="badge badge-success" style="margin-left: 6px" :title="$t('marketplace.verifiedHint')"><span class="mdi mdi-shield-check-outline"></span> {{ $t('marketplace.verified') }}</span>
              <span class="badge badge-neutral" style="margin-left: 6px">{{ entry.category }}</span>
            </div>
          </div>
          <p class="info-desc">{{ entry.description }}</p>
          <p v-if="entry.installs" class="cell-sub">{{ $t('marketplace.installsTitle', { installs: entry.installs.toLocaleString(locale), active: (entry.active ?? 0).toLocaleString(locale) }) }}</p>

          <div class="info-section">
            <div class="info-label">{{ $t('marketplace.version') }}</div>
            <select v-if="entry.versions.length > 1" class="form-select" :value="version || entry.version" @change="onVersionChange" :aria-label="$t('marketplace.version')">
              <option v-for="v in entry.versions" :key="v" :value="v">v{{ v }}<template v-if="entry.deprecated_versions?.includes(v)"> ({{ $t('marketplace.deprecatedVersion') }})</template></option>
            </select>
            <div v-else class="info-value">v{{ version || entry.version }}</div>
            <div v-if="entry.updated" class="cell-sub" style="margin-top: 4px">{{ $t('marketplace.updatedOn', { date: entry.updated }) }}</div>
          </div>

          <div class="info-section">
            <div class="info-label">{{ $t('marketplace.provisions') }}</div>
            <ul class="provision-list">
              <li v-for="(p, i) in provisions" :key="i" :class="{ 'prov-off': p.off }">
                <span class="mdi" :class="p.icon"></span>
                <span class="prov-text">
                  <span class="prov-name">{{ p.name }}</span>
                  <span class="cell-sub">{{ p.kind }}<template v-if="p.sub"> · {{ p.sub }}</template><template v-if="p.off"> · {{ $t('marketplace.notInstalled') }}</template></span>
                </span>
              </li>
            </ul>
            <p v-if="provisions.length" class="field-help" style="margin-top: 6px">{{ $t('marketplace.nameHint') }}</p>
          </div>

          <div v-if="entry.author" class="info-section">
            <div class="info-label">{{ $t('marketplace.author') }}</div>
            <div class="info-value">{{ entry.author.name }}</div>
            <div class="author-links">
              <a v-if="entry.author.website" :href="entry.author.website" target="_blank" rel="noopener" class="info-link">
                <span class="mdi mdi-web"></span>{{ $t('marketplace.website') }}</a>
              <a v-if="entry.author.email" :href="`mailto:${entry.author.email}`" class="info-link">
                <span class="mdi mdi-email-outline"></span>{{ $t('marketplace.email') }}</a>
            </div>
          </div>

          <a v-if="entry.homepage" :href="entry.homepage" target="_blank" rel="noopener" class="info-link">
            <span class="mdi mdi-open-in-new"></span>{{ $t('marketplace.homepage') }}</a>
        </div>
      </aside>

      <!-- Applications already using this template (matched by slug). -->
      <section v-if="appsUsing.length" class="card apps-card">
        <div class="card-body">
          <div class="apps-head">
            <h3 class="form-title" style="margin-bottom: 0">{{ $t('marketplace.inThisWorkspace') }}</h3>
            <span class="badge badge-neutral">{{ appsUsing.length }}</span>
          </div>
          <p class="field-help" style="margin: 4px 0 12px">{{ $t('marketplace.installsHint') }}</p>
          <ul class="apps-list">
            <li v-for="a in appsUsing" :key="a.id">
              <router-link :to="{ name: 'app-detail', params: { id: a.id } }" class="app-link">
                <span class="status-dot" :class="`status-${a.status}`"></span>{{ a.display_name || a.name }}
              </router-link>
            </li>
          </ul>
          <div v-if="upgradableInstall" class="apps-upgrade">
            <span class="badge badge-primary">{{ $t('marketplace.versionAvailable', { version: upgradableInstall.latest_version }) }}</span>
            <button v-if="ws.canEdit" class="btn btn-sm btn-primary" @click="openUpgrade(upgradableInstall)">
              <span class="mdi mdi-arrow-up-bold-circle-outline"></span>{{ $t('marketplace.upgrade') }}</button>
          </div>
          <p v-else class="field-help" style="margin-top: 10px">
            <span class="mdi mdi-check-circle-outline" style="color: var(--success-500)"></span>{{ $t('marketplace.upToDate') }}</p>
        </div>
      </section>
      </div>

      <!-- Right: install form -->
      <section class="card form-card">
        <div class="card-body">
          <h3 class="form-title">{{ $t('marketplace.configureInstall') }}</h3>
          <div v-if="installBlocked" class="warning-note" style="margin: 0 0 14px">
            <span class="mdi mdi-archive-alert-outline"></span>
            <div>
              <strong>{{ $t('marketplace.deprecatedTitle') }}</strong>
              <div v-if="entry.deprecation_note">{{ entry.deprecation_note }}</div>
              <div>{{ $t('marketplace.deprecatedNoNewInstalls') }}</div>
              <i18n-t v-if="entry.replaced_by" keypath="marketplace.replacedBy" tag="div">
                <template #name><router-link :to="{ name: 'template-install', params: { slug: entry.replaced_by } }">{{ entry.replaced_by }}</router-link></template>
              </i18n-t>
            </div>
          </div>
          <form @submit.prevent="review">
            <div class="form-group">
              <label class="form-label">{{ $t('apps.form.name') }}</label>
              <input v-model="form.name" class="form-input" :placeholder="entry.display_name" :aria-label="$t('apps.form.name')" />
              <p class="field-help">{{ $t('marketplace.displayNameHint', entry.applications > 1 ? 2 : 1) }}</p>
            </div>

            <LocationPicker v-model="form.location" :allow-pin="false" />

            <div v-for="inp in manifest?.inputs ?? []" :key="inp.key" class="form-group">
              <label class="form-label">
                {{ inp.label || inp.key }}
                <span v-if="inp.required && !inp.generate" style="color: var(--danger-500)">*</span>
              </label>
              <select v-if="inp.type === 'select'" v-model="form.inputs[inp.key]" class="form-select" :aria-label="inp.label || inp.key">
                <option v-for="o in inp.options ?? []" :key="o" :value="o">{{ o }}</option>
              </select>
              <TemplateSecretField
                v-else-if="inp.type === 'secret'"
                v-model="form.inputs[inp.key]"
                v-model:new-value="newSecrets[inp.key]"
                :label="inp.label || inp.key"
                :suggested-name="inp.default"
              />
              <label v-else-if="inp.type === 'bool'" class="checkbox-row">
                <input type="checkbox" :checked="form.inputs[inp.key] === 'true'" @change="setBool(inp.key, $event)" />
                <span class="text-sm">{{ $t('jobs.enabled') }}</span>
              </label>
              <input
                v-else
                v-model="form.inputs[inp.key]"
                class="form-input"
                :type="inp.type === 'password' ? 'password' : inp.type === 'number' ? 'number' : 'text'"
                :placeholder="inp.placeholder || (inp.generate ? $t('marketplace.autoGenerated') : '')"
                :aria-label="inp.label || inp.key"
              />
              <p v-if="inp.help" class="field-help">{{ inp.help }}</p>
            </div>

            <div v-for="db in manifest?.databases ?? []" :key="db.name" class="form-group">
              <label class="form-label">{{ $t('marketplace.databaseField', { engine: db.engine, name: db.name }) }}</label>
              <select v-model="form.placement[db.name]" class="form-select" :disabled="dedicatedOnly(db)" :aria-label="$t('marketplace.databaseField', { engine: db.engine, name: db.name })">
                <option v-if="!dedicatedOnly(db)" value="auto">{{ $t('marketplace.automaticReuseOrCreate') }}</option>
                <option value="dedicated">{{ $t('marketplace.newDedicatedInstance') }}</option>
                <option v-for="inst in instancesFor(db.engine)" :key="inst.id" :value="String(inst.id)">
                  {{ $t('marketplace.placement.useExisting', { name: inst.name }) }}
                </option>
              </select>
              <p class="field-help">{{ placementHint(db) }}</p>
            </div>

            <div class="form-actions">
              <button type="button" class="btn btn-secondary" @click="router.push({ name: 'marketplace' })">{{ $t('action.cancel') }}</button>
              <button type="submit" class="btn btn-primary" :disabled="installing || !ws.canEdit || installBlocked">{{ $t('marketplace.install') }}</button>
            </div>
          </form>
        </div>
      </section>
    </div>

    <!-- CONFIRMATION / LIVE PROGRESS -->
    <Teleport to="body">
      <!-- Review (before install) -->
      <AppModal v-if="(confirmOpen && entry) && (!installJob)" @close="confirmOpen = false">
        <div class="modal-header">
          <h3>{{ $t('marketplace.installTitle', { name: form.name || entry.display_name }) }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="confirmOpen = false"><span class="mdi mdi-close"></span></button>
        </div>
        <div class="modal-body">
          <i18n-t keypath="marketplace.willCreateHint" tag="p" class="text-muted text-sm" style="margin-bottom: 14px"><template #workspace><strong>{{ ws.contextLabel }}</strong></template></i18n-t>
          <dl class="review">
            <div class="review-row">
              <dt>{{ $t('marketplace.template') }}</dt>
              <dd>{{ entry.display_name }} <span class="cell-sub">v{{ version || entry.version }}</span></dd>
            </div>
            <div v-for="(group, kind) in reviewGroups" :key="kind" class="review-row">
              <dt>{{ kind }}</dt>
              <dd>
                <div v-for="(p, i) in group" :key="i">
                  <strong>{{ p.name }}</strong>
                  <span v-if="p.detail || p.sub" class="cell-sub"> — {{ p.detail || p.sub }}</span>
                </div>
              </dd>
            </div>
          </dl>
        </div>
        <div class="modal-footer">
          <button type="button" class="btn btn-secondary" @click="confirmOpen = false" :disabled="installing">{{ $t('marketplace.back') }}</button>
          <button type="button" class="btn btn-primary" :disabled="installing" @click="install">
            {{ installing ? $t('marketplace.installing') : $t('marketplace.confirmInstall') }}
          </button>
        </div>
      </AppModal>
      <!-- Live progress (during install) -->
      <AppModal v-else-if="(confirmOpen && entry) && installJob" @close="confirmOpen = false">
        <div class="modal-header">
          <h3>{{ installJob.status === 'failed' ? $t('notify.templateInstall.installFailed') : installJob.status === 'succeeded' ? $t('notify.templateInstall.installed', { name: form.name || entry.display_name }) : $t('marketplace.installingName', { name: form.name || entry.display_name }) }}</h3>
          <button v-if="installJob.status !== 'running'" class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')"
            @click="installJob.status === 'succeeded' ? openInstalled(installJob) : closeProgress()">
            <span class="mdi mdi-close"></span>
          </button>
        </div>
        <div class="modal-body">
          <ul class="install-steps">
            <li v-for="p in installJob.phases" :key="p.key" class="install-step" :class="`is-${p.status}`">
              <span class="mdi step-icon" :class="stepIcon(p.status)"></span>
              <span class="step-label">{{ p.label }}</span>
            </li>
          </ul>
          <p v-if="installJob.status === 'running' && installJob.message" class="install-msg">
            {{ installJob.message }}
          </p>
          <div v-else-if="installJob.status === 'failed'" class="danger-note" style="margin-top: 14px">
            <span class="mdi mdi-alert-outline"></span>
            <div>{{ installJob.error || $t('marketplace.installNotCompleted') }}</div>
          </div>
          <div v-if="installJob.warnings?.length" class="warning-note">
            <span class="mdi mdi-alert-outline"></span>
            <ul>
              <li v-for="w in installJob.warnings" :key="w">{{ w }}</li>
            </ul>
          </div>
        </div>
        <div v-if="installJob.status === 'failed'" class="modal-footer">
          <button type="button" class="btn btn-secondary" @click="closeProgress">{{ $t('marketplace.backToForm') }}</button>
        </div>
        <div v-else-if="installJob.status === 'succeeded' && installJob.warnings?.length" class="modal-footer">
          <button type="button" class="btn btn-primary" @click="openInstalled(installJob)">{{ $t('action.continue') }}</button>
        </div>
      </AppModal>
    </Teleport>

    <!-- EDIT (custom templates) -->
    <Teleport to="body">
      <AppModal v-if="editOpen" @close="editOpen = false">
        <div class="modal-header">
          <h3>{{ $t('marketplace.editTemplate') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="editOpen = false"><span class="mdi mdi-close"></span></button>
        </div>
        <form @submit.prevent="saveEdit">
          <div class="modal-body">
            <i18n-t keypath="marketplace.editManifestHint" tag="p" class="text-muted text-sm" style="margin-bottom: 12px"><template #field><code>name</code></template></i18n-t>
            <div v-if="editLoading" class="loading-page"><span class="spinner"></span></div>
            <textarea v-else v-model="editYaml" class="form-input mono" rows="16" spellcheck="false"></textarea>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="editOpen = false" :disabled="saving">{{ $t('action.cancel') }}</button>
            <button type="submit" class="btn btn-primary" :disabled="saving || editLoading || !editYaml.trim()">
              {{ saving ? $t('action.saving') : $t('marketplace.saveChanges') }}
            </button>
          </div>
        </form>
      </AppModal>
    </Teleport>

    <!-- DELETE CONFIRMATION (custom templates) -->
    <Teleport to="body">
      <AppModal v-if="deleteOpen && entry" dialog-class="modal-sm" @close="deleteOpen = false">
        <div class="modal-header">
          <h3>{{ $t('marketplace.deleteTitle', { name: entry.display_name }) }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="deleteOpen = false"><span class="mdi mdi-close"></span></button>
        </div>
        <div class="modal-body">
          <div class="danger-note">
            <span class="mdi mdi-alert-outline"></span>
            <div>{{ $t('marketplace.deleteHint') }}</div>
          </div>
        </div>
        <div class="modal-footer">
          <button type="button" class="btn btn-secondary" @click="deleteOpen = false" :disabled="deleting">{{ $t('action.cancel') }}</button>
          <button type="button" class="btn btn-danger" :disabled="deleting" @click="confirmDelete">
            {{ deleting ? $t('appDetail.danger.deleting') : $t('marketplace.deleteTemplate') }}
          </button>
        </div>
      </AppModal>
    </Teleport>

    <!-- UPGRADE PREVIEW -->
    <Teleport to="body">
      <AppModal v-if="upgradeTarget" @close="upgradeTarget = null">
        <div class="modal-header">
          <h3>{{ $t('marketplace.upgradeTitle', { name: upgradeTarget.template_display_name }) }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="upgradeTarget = null"><span class="mdi mdi-close"></span></button>
        </div>
        <div class="modal-body">
          <div v-if="upgradePlanErr" class="danger-note"><span class="mdi mdi-alert-outline"></span><div>{{ upgradePlanErr }}</div></div>
          <div v-else-if="!upgradePlan" class="text-muted text-sm">{{ $t('marketplace.computingChanges') }}</div>
          <template v-else>
            <p class="text-sm" style="margin-bottom: 12px">
              <code>v{{ upgradePlan.from_version }}</code> → <code>v{{ upgradePlan.to_version }}</code>
            </p>

            <div v-if="upgradePlan.breaking" class="danger-note" style="margin-bottom: 12px">
              <span class="mdi mdi-alert-octagon-outline"></span><div>{{ $t('marketplace.breakingUpgrade') }}</div>
            </div>
            <div v-if="upgradePlan.latest_version && upgradePlan.latest_version !== upgradePlan.to_version" class="warning-note" style="margin: 0 0 12px">
              <span class="mdi mdi-stairs-up"></span>
              <div>{{ $t('marketplace.steppedUpgrade', { latest: upgradePlan.latest_version, to: upgradePlan.to_version }) }}</div>
            </div>
            <div v-if="upgradePlan.releases?.length" class="upg-releases">
              <p class="text-sm" style="font-weight: 600">{{ $t('marketplace.releaseNotes') }}</p>
              <div v-for="r in upgradePlan.releases" :key="r.version" class="upg-release">
                <div class="upg-release-head">
                  <code>v{{ r.version }}</code>
                  <span v-if="r.breaking" class="badge badge-danger">{{ $t('marketplace.breaking') }}</span>
                  <span v-if="r.released" class="cell-sub">{{ r.released }}</span>
                </div>
                <div v-if="r.notes" class="upg-release-notes">{{ r.notes }}</div>
              </div>
            </div>

            <div v-for="a in upgradePlan.apps" :key="a.name" class="upg-app">
              <div class="upg-app-name"><span class="mdi mdi-cube-outline"></span> {{ a.name }}</div>
              <ul class="upg-list">
                <li v-if="a.image_changed">{{ $t('marketplace.image') }}<code>{{ a.old_image }}</code> → <code>{{ a.new_image }}</code></li>
                <li v-for="e in a.env" :key="e.key">{{ $t('marketplace.env') }}<code>{{ e.key }}</code>
                  <span class="badge" :class="{ 'badge-success': e.kind === 'added', 'badge-warning': e.kind === 'changed', 'badge-neutral': e.kind === 'removed' }">{{ e.kind === 'removed' ? $t('marketplace.teardown.removed') : $t(`marketplace.envChange.${e.kind}`) }}</span>
                  <span v-if="e.secret" class="text-muted">{{ $t('marketplace.secret') }}</span>
                </li>
                <li v-for="m in a.new_mounts" :key="m">{{ $t('marketplace.newMount') }}<code>{{ m }}</code></li>
                <li v-if="a.command_changed">{{ $t('marketplace.command') }}<code>{{ argsLabel(a.new_command) }}</code></li>
                <li v-if="a.entrypoint_changed">{{ $t('marketplace.entrypoint') }}<code>{{ argsLabel(a.new_entrypoint) }}</code></li>
                <li v-if="!a.image_changed && !a.env?.length && !a.new_mounts?.length && !a.command_changed && !a.entrypoint_changed" class="text-muted">{{ $t('marketplace.noChanges') }}</li>
              </ul>
            </div>

            <p v-if="upgradePlan.new_volumes?.length" class="text-sm">{{ $t('marketplace.newVolumes') }}<code v-for="v in upgradePlan.new_volumes" :key="v" style="margin-right: 4px">{{ v }}</code></p>
            <p v-if="upgradePlan.new_configs?.length" class="text-sm">{{ $t('marketplace.newConfigs') }}<code v-for="c in upgradePlan.new_configs" :key="c" style="margin-right: 4px">{{ c }}</code></p>

            <div v-if="upgradePlan.jobs?.length" class="text-sm">
              {{ $t('marketplace.upgradeJobs') }}
              <ul class="upg-list">
                <li v-for="j in upgradePlan.jobs" :key="j.name">
                  <code>{{ j.name }}</code>
                  <span class="badge" :class="{ 'badge-success': j.kind === 'added', 'badge-warning': j.kind === 'changed', 'badge-neutral': j.kind === 'removed' }">{{ j.kind === 'removed' ? $t('marketplace.teardown.removed') : $t(`marketplace.envChange.${j.kind}`) }}</span>
                  <span class="text-muted">{{ $t('marketplace.jobRunsIn', { when: jobTrigger(j.schedule, j.run_policy), app: j.app }) }}</span>
                </li>
              </ul>
            </div>

            <div v-if="upgradePlan.new_inputs?.length" class="upg-inputs">
              <p class="text-sm" style="font-weight: 600">{{ $t('marketplace.newSettingsToProvide') }}</p>
              <div v-for="inp in upgradePlan.new_inputs" :key="inp.key" class="form-group" style="margin-bottom: 8px">
                <label class="form-label">{{ inp.label || inp.key }}<span v-if="inp.required" style="color: var(--danger-600)"> *</span></label>
                <TemplateSecretField
                  v-if="inp.type === 'secret'"
                  v-model="upgradeInputs[inp.key]"
                  v-model:new-value="upgradeNewSecrets[inp.key]"
                  :label="inp.label || inp.key"
                  :suggested-name="inp.default"
                />
                <select v-else-if="inp.type === 'select'" v-model="upgradeInputs[inp.key]" class="form-select" :aria-label="inp.label || inp.key">
                  <option v-for="o in inp.options ?? []" :key="o" :value="o">{{ o }}</option>
                </select>
                <input v-else v-model="upgradeInputs[inp.key]" class="form-input" :placeholder="inp.help || ''" :aria-label="inp.label || inp.key" />
              </div>
            </div>

            <div v-if="upgradePlan.warnings?.length" class="danger-note" style="margin-top: 12px">
              <span class="mdi mdi-alert-outline"></span>
              <div>
                <strong>{{ $t('marketplace.appliedManually') }}</strong>
                <ul class="upg-list">
                  <li v-for="(wn, idx) in upgradePlan.warnings" :key="idx">{{ wn }}</li>
                </ul>
              </div>
            </div>
          </template>
        </div>
        <div class="modal-footer">
          <button type="button" class="btn btn-secondary" :disabled="upgrading" @click="upgradeTarget = null">{{ $t('action.cancel') }}</button>
          <button type="button" class="btn btn-primary" :disabled="!upgradePlan || upgrading || upgradeMissingInput" @click="confirmUpgrade">
            {{ upgrading ? $t('marketplace.upgrading') : $t('marketplace.upgradeToVersion', { version: upgradePlan?.to_version ?? '' }) }}
          </button>
        </div>
      </AppModal>
    </Teleport>
  </div>
</template>

<style scoped>
.header-left {
  display: flex;
  align-items: center;
  gap: 10px;
}
.header-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
.mono {
  font-family: var(--font-mono, monospace);
  font-size: 12px;
}
.danger-note {
  display: flex;
  gap: 10px;
  font-size: 13px;
  color: var(--text-primary);
  background: var(--danger-50, rgba(220, 38, 38, 0.06));
  border: 1px solid var(--danger-200, rgba(220, 38, 38, 0.2));
  border-radius: var(--radius);
  padding: 12px;
}
.danger-note .mdi {
  color: var(--danger-500);
  font-size: 20px;
  flex-shrink: 0;
}
.install-layout {
  display: grid;
  grid-template-columns: 320px 1fr;
  gap: 16px;
  align-items: start;
}
.info-head {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 12px;
}
.template-icon {
  width: 44px;
  height: 44px;
  border-radius: var(--radius);
  background: var(--primary-50);
  color: var(--primary-600);
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  flex-shrink: 0;
}
.template-icon img {
  width: 28px;
  height: 28px;
  object-fit: contain;
}
.template-icon .mdi {
  font-size: 24px;
}
.info-desc {
  font-size: 13px;
  color: var(--text-muted);
  margin-bottom: 16px;
}
.info-section {
  margin-bottom: 16px;
}
.info-label {
  font-size: 12px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--text-muted);
  margin-bottom: 6px;
}
.info-value {
  font-size: 14px;
  color: var(--text-primary);
}
.provision-list {
  list-style: none;
  padding: 0;
  margin: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.provision-list li.prov-off {
  opacity: 0.5;
}
.provision-list li {
  font-size: 13px;
  color: var(--text-primary);
  display: flex;
  align-items: baseline;
  gap: 6px;
}
.provision-list .prov-text {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.provision-list .mdi {
  color: var(--text-muted);
}
.provision-list .prov-name {
  font-weight: 500;
  overflow-wrap: anywhere;
}
.provision-list .cell-sub {
  overflow-wrap: anywhere;
}
.info-link {
  font-size: 13px;
  color: var(--primary-600);
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.author-links {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  margin-top: 6px;
}
.form-title {
  font-size: 15px;
  font-weight: 600;
  margin-bottom: 16px;
}
.field-help {
  font-size: 12px;
  color: var(--text-muted);
  margin-top: 4px;
}
.checkbox-row {
  display: flex;
  align-items: center;
  gap: 8px;
}
.form-actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  margin-top: 20px;
}
.review {
  margin: 0;
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.review-row {
  display: grid;
  grid-template-columns: 110px 1fr;
  gap: 12px;
  align-items: start;
}
.review-row dt {
  font-size: 12px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--text-muted);
}
.review-row dd {
  margin: 0;
  font-size: 13px;
  color: var(--text-primary);
}
@media (max-width: 720px) {
  .install-layout {
    grid-template-columns: 1fr;
  }
}

/* --- Live install progress stepper --- */
.install-steps {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.install-step {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 10px;
  border-radius: var(--radius);
  font-size: 14px;
  color: var(--text-muted);
  transition: background 0.15s, color 0.15s;
}
.install-step .step-icon {
  font-size: 18px;
  flex-shrink: 0;
  color: var(--text-muted);
}
.install-step.is-active {
  background: var(--primary-50);
  color: var(--text-primary);
  font-weight: 600;
}
.install-step.is-active .step-icon {
  color: var(--primary-600);
}
.install-step.is-done {
  color: var(--text-primary);
}
.install-step.is-done .step-icon {
  color: var(--success-500, #16a34a);
}
.install-step.is-error .step-icon {
  color: var(--danger-500);
}
.install-step.is-warning .step-icon {
  color: var(--warning-600);
}
.warning-note {
  display: flex;
  gap: 10px;
  margin-top: 14px;
  padding: 10px 12px;
  border-radius: var(--radius);
  background: var(--warning-50);
  color: var(--warning-600);
  font-size: 13px;
  line-height: 1.5;
}
.warning-note ul {
  margin: 0;
  padding-left: 16px;
}
.install-msg {
  margin-top: 12px;
  font-size: 13px;
  color: var(--text-muted);
  text-align: center;
}
.mdi-spin {
  animation: mdi-spin 0.9s linear infinite;
}
@keyframes mdi-spin {
  to {
    transform: rotate(360deg);
  }
}

/* Left column: stacks the info card and the "in this workspace" apps card. */
.install-side {
  display: flex;
  flex-direction: column;
  gap: 16px;
}
.apps-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.apps-list {
  list-style: none;
  margin: 0 0 4px;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.app-link {
  font-size: 13px;
  color: var(--primary-600);
  display: inline-flex;
  align-items: center;
  gap: 6px;
  width: fit-content;
}
.app-link:hover {
  text-decoration: underline;
}
.status-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--text-muted);
  flex-shrink: 0;
}
.status-running {
  background: var(--success-500, #16a34a);
}
.status-failed {
  background: var(--danger-500, #dc2626);
}
.status-deploying {
  background: var(--warning-500, #d97706);
}
.apps-upgrade {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--border-primary);
}
/* Upgrade preview modal. */
.upg-app {
  padding: 8px 0;
  border-top: 1px solid var(--border-primary);
}
.upg-app:first-of-type {
  border-top: none;
}
.upg-app-name {
  font-weight: 600;
  font-size: 13px;
  display: flex;
  align-items: center;
  gap: 6px;
}
.upg-list {
  margin: 4px 0 0;
  padding-left: 20px;
  font-size: 13px;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.upg-list .badge {
  margin-left: 4px;
}
.upg-releases {
  margin-bottom: 12px;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--border-primary);
}
.upg-release + .upg-release {
  margin-top: 8px;
}
.upg-release-head {
  display: flex;
  align-items: center;
  gap: 8px;
}
/* Notes are authored as Markdown but rendered as text, so their line breaks must survive. */
.upg-release-notes {
  margin-top: 4px;
  font-size: 13px;
  white-space: pre-wrap;
  max-height: 220px;
  overflow-y: auto;
  color: var(--text-secondary);
}
.upg-inputs {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--border-primary);
}
</style>
