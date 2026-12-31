<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { adminApi } from '@/api/admin'
import type { SettingInput } from '@/api/admin'
import type { AuthAccessStatus, GeoIPStatus, PlatformSetting, TelemetryStatus } from '@/api/types'
import { useNotificationStore } from '@/stores/notification'

const notify = useNotificationStore()

// Fixed at boot from env since they gate who can become a principal; shown read-only so admins find them.
const authAccess = ref<AuthAccessStatus | null>(null)

const ENV_ACCESS: { key: keyof AuthAccessStatus; label: string; env: string }[] = [
  { key: 'registration_enabled', label: 'Allow self-service sign-up', env: 'MIABI_REGISTRATION_ENABLED' },
  { key: 'password_reset_enabled', label: 'Allow self-service password reset', env: 'MIABI_PASSWORD_RESET_ENABLED' },
]

async function loadAuthAccess() {
  try {
    authAccess.value = (await adminApi.authAccess()).data.data ?? null
  } catch {
    authAccess.value = null
  }
}

const geoip = ref<GeoIPStatus | null>(null)

async function loadGeoIP() {
  try {
    geoip.value = (await adminApi.geoipStatus()).data.data ?? null
  } catch {
    geoip.value = null
  }
}

const geoipCreditMissing = computed(() => {
  const g = geoip.value
  if (!g || original.value.geoip_origin || original.value.geoip_url) return false
  return g.credit === 'required' || (g.credit === 'unknown' && g.country_data)
})

function useSuggestedCredit() {
  const s = geoip.value?.suggested
  if (!s) return
  values.value.geoip_origin = s.origin
  values.value.geoip_url = s.url ?? ''
}

const loading = ref(false)
const saving = ref(false)
const saveFailed = ref(false)
const AUTOSAVE_DELAY_MS = 700

// Read-only encryption posture (per-workspace keys + auto-rotation + gateway config encryption).
const encryption = ref<{ encryption_enabled: boolean; per_workspace_keys: boolean; auto_rotate: boolean; rotate_months: number; gateway_config_encryption: boolean } | null>(null)
const telemetry = ref<TelemetryStatus | null>(null)

// Edited values, keyed by setting key.
const values = ref<Record<string, string>>({})
const types = ref<Record<string, PlatformSetting['type']>>({})
// Re-forced on every boot, so an edit would revert on restart.
const pinned = ref<Set<string>>(new Set())
// Originally-loaded values, for dirty comparison.
const original = ref<Record<string, string>>({})
// API key order, preserved for the generic "Other" section.
const keys = ref<string[]>([])

interface SectionDef {
  id: string
  title: string
  keys: string[]
  labels: Record<string, string>
  /** Explains the section where its fields need context the labels cannot carry. */
  note?: string
  noteLink?: { label: string; to?: string; href?: string }
}

const SECTIONS: SectionDef[] = [
  {
    id: 'access',
    title: 'Registration & access',
    keys: ['require_email_verification', 'allowed_signup_domains', 'invitation_signup_enabled', 'workspace_creation'],
    labels: {
      require_email_verification: 'Require email verification',
      allowed_signup_domains: 'Allowed signup domains (CSV, blank = any)',
      invitation_signup_enabled: 'Let invitees create their account from the invitation, even while sign-up is closed',
      workspace_creation: 'Who can create workspaces (platform admins always can)',
    },
  },
  {
    id: 'platform',
    title: 'Platform',
    keys: ['default_workspace_role', 'custom_labels_enabled', 'repo_pipelines_enabled', 'control_manager_mode'],
    labels: {
      default_workspace_role: 'Default workspace role',
      custom_labels_enabled: 'Allow custom container labels (Traefik &c.) — fleet-wide kill-switch',
      repo_pipelines_enabled: 'Allow pipelines from .miabi/pipeline.yaml — fleet-wide kill-switch',
      control_manager_mode: 'Control manager — observe reports only; enforce redeploys missing workloads, but restarts containers stopped outside Miabi only for apps that opt in',
    },
  },
  {
    id: 'limits',
    title: 'Limits & retention',
    keys: ['max_workspaces_per_user', 'max_workspace_memberships_per_user', 'audit_log_retention_days'],
    labels: {
      max_workspaces_per_user: 'Default max workspaces per user — owned (−1 = unlimited, 0 = none)',
      max_workspace_memberships_per_user: 'Default max workspaces per user — joined as member (−1 = unlimited, 0 = none)',
      audit_log_retention_days: 'Audit log retention (days)',
    },
    // An operator who changes a limit and sees no effect would otherwise assume it is broken.
    note: 'The workspace limits apply install-wide. With an Enterprise licence each organization can carry its own instead, set on the organization —',
    noteLink: { label: 'Organizations', to: '/admin/organizations' },
  },
  {
    id: 'resources',
    title: 'Resource limits',
    keys: ['max_cpu_cores', 'max_memory_mb'],
    labels: {
      max_cpu_cores: 'Max CPU cores per app (0 = unlimited)',
      max_memory_mb: 'Max memory per app, MB (0 = unlimited)',
    },
  },
  {
    id: 'geoip',
    title: 'GeoIP attribution',
    keys: ['geoip_origin', 'geoip_url'],
    labels: {
      geoip_origin: 'Source of the GeoIP database (blank = no credit)',
      geoip_url: 'Link to the source',
    },
    note: 'Shown under the Analytics world map, and behind an info icon next to the country lists. Free databases such as GeoLite2 and DB-IP Lite require it. This does not download a database —',
    noteLink: { label: 'Where to get one', href: 'https://docs.miabi.io/docs/operations/analytics#geoip-database' },
  },
]

// System-managed keys: shown read-only, never editable, and excluded from saves.
const READONLY_KEYS = new Set(['install_id'])
const READONLY_LABELS: Record<string, string> = { install_id: 'Install ID' }


const PLACEHOLDERS: Record<string, string> = {
  geoip_origin: 'IP Geolocation by DB-IP',
  geoip_url: 'https://db-ip.com',
}

const URL_KEYS = new Set(['geoip_url'])

function isWebURL(v: string): boolean {
  try {
    const u = new URL(v)
    return /^https?:\/\//i.test(v) && !u.username && !u.password
  } catch {
    return false
  }
}

const CHOICES: Record<string, string[]> = {
  default_workspace_role: ['viewer', 'developer', 'admin', 'owner'],
  control_manager_mode: ['observe', 'enforce', 'off'],
  workspace_creation: ['anyone', 'except_invited', 'admins_only'],
}

// All keys explicitly placed in a known section.
const knownKeys = computed(() => new Set(SECTIONS.flatMap((s) => s.keys)))

// Keys present in the loaded data but not in any known section (excluding read-only).
const otherKeys = computed(() => keys.value.filter((k) => !knownKeys.value.has(k) && !READONLY_KEYS.has(k)))

// Read-only, system-managed settings surfaced for reference (e.g. install_id).
const readonlyItems = computed(() =>
  keys.value
    .filter((k) => READONLY_KEYS.has(k))
    .map((k) => ({ key: k, label: READONLY_LABELS[k] ?? k, value: values.value[k] ?? '' }))
)

// Sections that actually have at least one loaded setting.
const visibleSections = computed(() =>
  SECTIONS.map((s) => ({
    ...s,
    keys: s.keys.filter((k) => keys.value.includes(k)),
  })).filter((s) => s.keys.length > 0)
)

function friendlyLabel(section: SectionDef | null, key: string): string {
  return section?.labels[key] ?? key
}

const dirty = computed(() =>
  keys.value.some((k) => values.value[k] !== original.value[k])
)

function sectionDirty(sectionKeys: string[]): boolean {
  return sectionKeys.some((k) => values.value[k] !== original.value[k])
}

// The server treats an empty limit as "use the default", so a half-typed number is held back.
function savable(key: string): boolean {
  if (READONLY_KEYS.has(key) || pinned.value.has(key)) return false
  if (values.value[key] === original.value[key]) return false
  const url = values.value[key].trim()
  if (URL_KEYS.has(key) && url && !isWebURL(url)) return false
  return types.value[key] !== 'int' || /^-?\d+$/.test(values.value[key].trim())
}

// A key edited again since the save keeps its local value instead of the server's response.
function applySettings(settings: PlatformSetting[], keepEdits?: Record<string, string>) {
  const nextValues: Record<string, string> = {}
  const nextOriginal: Record<string, string> = {}
  const nextTypes: Record<string, PlatformSetting['type']> = {}
  const nextKeys: string[] = []
  const nextPinned = new Set<string>()
  for (const s of settings) {
    const server = s.value ?? ''
    const local = values.value[s.key]
    const editedSince = keepEdits && local !== undefined && local !== (keepEdits[s.key] ?? original.value[s.key])
    nextOriginal[s.key] = server
    nextValues[s.key] = editedSince ? local : server
    nextTypes[s.key] = s.type
    nextKeys.push(s.key)
    if (s.pinned) nextPinned.add(s.key)
  }
  pinned.value = nextPinned
  values.value = nextValues
  types.value = nextTypes
  original.value = nextOriginal
  keys.value = nextKeys
}

async function load() {
  loading.value = true
  try {
    const res = await adminApi.listSettings()
    applySettings(res.data.data ?? [])
    encryption.value = (await adminApi.getEncryptionInfo()).data.data
    telemetry.value = (await adminApi.telemetryStatus().catch(() => null))?.data.data ?? null
  } catch (e) {
    notify.apiError(e)
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  load()
  loadAuthAccess()
  loadGeoIP()
})

let saveTimer: ReturnType<typeof setTimeout> | undefined

function scheduleSave() {
  clearTimeout(saveTimer)
  saveTimer = setTimeout(save, AUTOSAVE_DELAY_MS)
}

watch(values, scheduleSave, { deep: true })

onBeforeUnmount(() => {
  clearTimeout(saveTimer)
  save()
})

async function save() {
  if (saving.value) return
  const changed = keys.value.filter(savable)
  if (!changed.length) return
  saving.value = true
  const sent = Object.fromEntries(changed.map((key) => [key, values.value[key]]))
  try {
    const payload: SettingInput[] = changed.map((key) => ({
      key,
      value: sent[key],
      type: types.value[key] ?? 'string',
    }))
    const res = await adminApi.updateSettings(payload)
    applySettings(res.data.data ?? [], sent)
    saveFailed.value = false
    notify.success('Settings saved')
  } catch (e) {
    saveFailed.value = true
    notify.apiError(e)
    return
  } finally {
    saving.value = false
  }
  if (keys.value.some(savable)) scheduleSave()
}

// v-model on a number input writes a number; the API takes every value as a string.
function setValue(key: string, e: Event) {
  values.value[key] = (e.target as HTMLInputElement).value
}

function boolValue(key: string): boolean {
  return values.value[key] === 'true'
}

function setBool(key: string, checked: boolean) {
  values.value[key] = checked ? 'true' : 'false'
}
</script>

<template>

    <div class="page-header">
      <h1>Platform Settings</h1>
      <span v-if="!loading && keys.length" class="save-status text-sm" :class="{ 'text-danger': saveFailed, 'text-muted': !saveFailed }">
        <template v-if="saving"><span class="mdi mdi-loading mdi-spin"></span> Saving…</template>
        <template v-else-if="saveFailed"><span class="mdi mdi-alert-circle-outline"></span> Not saved</template>
        <template v-else-if="dirty">Unsaved changes</template>
        <template v-else><span class="mdi mdi-check"></span> All changes saved</template>
      </span>
    </div>

    <div v-if="loading" class="spinner"></div>

    <template v-else>
      <div class="space-y">
        <!-- Encryption posture (read-only; operator-configured via env) -->
        <div v-if="encryption" class="card">
          <div class="card-body">
            <h2 class="card-title">Encryption</h2>
            <p class="text-muted text-sm" style="margin-bottom: 12px">
              Secrets are encrypted at rest. Per-workspace keys, auto-rotation, and gateway config
              encryption are configured via environment variables. A workspace's owners and admins rotate
              its keys from the workspace settings, at most once every 6 months.
            </p>
            <div class="enc-grid">
              <span class="text-muted">Encryption</span>
              <span class="badge" :class="encryption.encryption_enabled ? 'badge-success' : 'badge-danger'">{{ encryption.encryption_enabled ? 'enabled' : 'disabled (no key)' }}</span>
              <span class="text-muted">Per-workspace keys</span>
              <span class="badge" :class="encryption.per_workspace_keys ? 'badge-success' : 'badge-neutral'">{{ encryption.per_workspace_keys ? 'on' : 'off' }}</span>
              <span class="text-muted">Auto-rotation</span>
              <span class="badge" :class="encryption.auto_rotate ? 'badge-success' : 'badge-neutral'">{{ encryption.auto_rotate ? `every ${encryption.rotate_months} months` : 'off' }}</span>
              <span class="text-muted" title="Encryption of the config Miabi sends to Goma Gateway (middleware rules &amp; TLS), via GOMA_CONFIG_ENCRYPTION_KEY">Gateway config encryption</span>
              <span class="badge" :class="encryption.gateway_config_encryption ? 'badge-success' : 'badge-neutral'">{{ encryption.gateway_config_encryption ? 'enabled' : 'disabled (no key)' }}</span>
            </div>
          </div>
        </div>

        <div class="card">
          <div class="card-body settings-link">
            <div>
              <h2 class="card-title">Networking</h2>
              <p class="text-muted text-sm">Address ranges, the subnet pool and every subnet handed out from it.</p>
            </div>
            <router-link to="/admin/networks" class="btn btn-secondary btn-sm"><span class="mdi mdi-lan"></span> Open Networks</router-link>
          </div>
        </div>

        <div class="card">
          <div class="card-body settings-link">
            <div>
              <h2 class="card-title">Maintenance</h2>
              <p class="text-muted text-sm">Read-only or full maintenance, now or scheduled, with paused work and advance notice.</p>
            </div>
            <router-link to="/admin/maintenance" class="btn btn-secondary btn-sm"><span class="mdi mdi-wrench-clock"></span> Open Maintenance</router-link>
          </div>
        </div>

        <div v-if="telemetry" class="card">
          <div class="card-body">
            <h2 class="card-title">Telemetry</h2>
            <p class="text-muted text-sm" style="margin-bottom: 12px">
              Help improve Miabi by sharing anonymous installation statistics with the Miabi maintainers.
            </p>
            <div class="enc-grid">
              <span class="text-muted" title="MIABI_TELEMETRY, DO_NOT_TRACK">Telemetry</span>
              <span class="badge" :class="telemetry.enabled ? 'badge-success' : 'badge-neutral'">{{ telemetry.enabled ? 'enabled' : 'disabled' }}</span>
            </div>
            <p class="form-hint text-muted" style="margin-top: 10px">
              Set by environment: <span class="mono">MIABI_TELEMETRY=false</span> or <span class="mono">DO_NOT_TRACK=1</span> turns it off.
              <a href="https://docs.miabi.io/docs/operations/telemetry" target="_blank" rel="noopener">Learn more</a>
            </p>
          </div>
        </div>

        <!-- System-managed, read-only (e.g. install_id) -->
        <div v-if="readonlyItems.length" class="card">
          <div class="card-body">
            <div class="section-title">Deployment</div>
            <div v-for="item in readonlyItems" :key="item.key" class="setting-row">
              <div class="setting-label">
                <label class="form-label">{{ item.label }}</label>
                <div class="form-hint text-muted">{{ item.key }} · read-only</div>
              </div>
              <div class="setting-control">
                <input class="form-input mono" :value="item.value" readonly disabled />
              </div>
            </div>
          </div>
        </div>

        <!-- Known sections -->
        <div v-for="section in visibleSections" :key="section.id" class="card">
          <div class="card-body">
            <div class="section-title">
              {{ section.title }}
              <span v-if="sectionDirty(section.keys)" class="text-muted unsaved">unsaved</span>
            </div>
            <p v-if="section.note" class="form-hint" style="margin: -4px 0 14px">
              {{ section.note }}
              <template v-if="section.noteLink">
                <router-link v-if="section.noteLink.to" :to="section.noteLink.to">{{ section.noteLink.label }}</router-link>
                <a v-else :href="section.noteLink.href" target="_blank" rel="noopener">{{ section.noteLink.label }}</a>
              </template>
            </p>

            <template v-if="section.id === 'access' && authAccess">
              <div v-for="item in ENV_ACCESS" :key="item.key" class="setting-row">
                <div class="setting-label">
                  <label class="form-label">{{ item.label }}</label>
                  <div class="form-hint text-muted">
                    {{ item.env }} · set by environment, applied at boot
                  </div>
                  <div
                    v-if="item.key === 'registration_enabled' && authAccess.blocked"
                    class="form-hint text-warning"
                  >
                    {{ authAccess.blocked }}
                  </div>
                </div>
                <div class="setting-control">
                  <span class="badge" :class="authAccess[item.key] ? 'badge-success' : 'badge-neutral'">
                    {{ authAccess[item.key] ? 'enabled' : 'disabled' }}
                  </span>
                </div>
              </div>
            </template>

            <template v-if="section.id === 'geoip' && geoip">
              <div v-if="geoipCreditMissing" class="geoip-warning" role="status">
                <span class="mdi mdi-alert-outline"></span>
                <span v-if="geoip.credit === 'required'">
                  The licence of the database in use requires a credit, and none is set.
                </span>
                <span v-else>
                  Analytics is showing countries without a credit. Check whether your database's licence requires one.
                </span>
                <button v-if="geoip.suggested" type="button" class="btn btn-secondary btn-sm" @click="useSuggestedCredit">
                  Use “{{ geoip.suggested.origin }}”
                </button>
              </div>
              <div v-if="geoip.database" class="setting-row">
                <div class="setting-label">
                  <span class="form-label">Database in use</span>
                  <div class="form-hint text-muted">Reported by the gateway · read-only</div>
                </div>
                <div class="setting-control geoip-db">
                  <span class="mono">{{ geoip.database.type }}</span>
                  <span v-if="geoip.database.built_at" class="form-hint text-muted">built {{ new Date(geoip.database.built_at * 1000).toLocaleDateString() }}</span>
                </div>
              </div>
            </template>

            <div v-for="key in section.keys" :key="key" class="setting-row">
              <div class="setting-label">
                <label class="form-label" :for="`set-${key}`">{{ friendlyLabel(section, key) }}</label>
                <div class="form-hint text-muted">
                  {{ key }}<template v-if="pinned.has(key)"> · set by environment</template>
                </div>
              </div>
              <div class="setting-control">
                <label v-if="types[key] === 'bool'" class="switch">
                  <input
                    :id="`set-${key}`"
                    type="checkbox"
                    :checked="boolValue(key)"
                    :disabled="pinned.has(key)"
                    @change="setBool(key, ($event.target as HTMLInputElement).checked)"
                  />
                </label>
                <select
                  v-else-if="CHOICES[key]"
                  :id="`set-${key}`"
                  v-model="values[key]"
                  class="form-select"
                  :disabled="pinned.has(key)"
                >
                  <option v-for="c in CHOICES[key]" :key="c" :value="c">{{ c }}</option>
                  <!-- Console mode is env-only; listed so a pinned value displays. -->
                  <option v-if="values[key] && !CHOICES[key].includes(values[key])" :value="values[key]">{{ values[key] }}</option>
                </select>
                <input
                  v-else-if="types[key] === 'int'"
                  :id="`set-${key}`"
                  :value="values[key]"
                  @input="setValue(key, $event)"
                  type="number"
                  min="-1"
                  step="1"
                  class="form-input"
                  :disabled="pinned.has(key)"
                />
                <input
                  v-else
                  :id="`set-${key}`"
                  v-model="values[key]"
                  :type="URL_KEYS.has(key) ? 'url' : 'text'"
                  :placeholder="PLACEHOLDERS[key]"
                  class="form-input"
                  :disabled="pinned.has(key)"
                />
              </div>
            </div>
          </div>
        </div>

        <!-- Other / unknown settings -->
        <div v-if="otherKeys.length" class="card">
          <div class="card-body">
            <div class="section-title">
              Other
              <span v-if="sectionDirty(otherKeys)" class="text-muted unsaved">unsaved</span>
            </div>

            <div v-for="key in otherKeys" :key="key" class="setting-row">
              <div class="setting-label">
                <label class="form-label" :for="`set-${key}`">{{ key }}</label>
                <div class="form-hint text-muted">{{ key }}</div>
              </div>
              <div class="setting-control">
                <label v-if="types[key] === 'bool'" class="switch">
                  <input
                    :id="`set-${key}`"
                    type="checkbox"
                    :checked="boolValue(key)"
                    @change="setBool(key, ($event.target as HTMLInputElement).checked)"
                  />
                </label>
                <input
                  v-else-if="types[key] === 'int'"
                  :id="`set-${key}`"
                  :value="values[key]"
                  @input="setValue(key, $event)"
                  type="number"
                  class="form-input"
                />
                <input
                  v-else
                  :id="`set-${key}`"
                  v-model="values[key]"
                  type="text"
                  class="form-input"
                />
              </div>
            </div>
          </div>
        </div>

        <div v-if="!keys.length" class="card">
          <div class="card-body text-muted">No platform settings available.</div>
        </div>
      </div>
    </template>

</template>

<style scoped>
.geoip-warning { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; margin-bottom: 4px; font-size: 13px; color: var(--warning-600); }
.geoip-db { flex-direction: column; align-items: flex-end; gap: 2px; }
.settings-link { display: flex; align-items: center; justify-content: space-between; gap: 16px; }
.card-title { font-size: 15px; font-weight: 600; margin: 0 0 4px; }
.mono { font-family: 'JetBrains Mono', monospace; font-size: 12px; }
.enc-grid { display: grid; grid-template-columns: max-content max-content; gap: 8px 16px; align-items: center; }
.section-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 11px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.08em;
  color: var(--text-secondary, var(--text-muted));
  margin-bottom: 12px;
}

.save-status {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.unsaved {
  font-size: 10px;
  font-weight: 500;
  text-transform: none;
  letter-spacing: 0;
}

.setting-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 12px 0;
  border-bottom: 1px solid var(--border-primary);
}

.setting-row:last-child {
  border-bottom: none;
  padding-bottom: 0;
}

.setting-label {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.setting-label .form-label {
  margin-bottom: 0;
}

.setting-control {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: flex-end;
  min-width: 200px;
  max-width: 280px;
}

.setting-control .form-input {
  width: 100%;
}

.switch {
  display: inline-flex;
  align-items: center;
}

.switch input[type='checkbox'] {
  width: 18px;
  height: 18px;
  cursor: pointer;
}


.space-y {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

</style>
