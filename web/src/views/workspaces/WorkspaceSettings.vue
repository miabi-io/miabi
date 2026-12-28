<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useWorkspaceStore } from '@/stores/workspace'
import { useNotificationStore } from '@/stores/notification'
import { workspaceApi, type DeletionJob } from '@/api/workspaces'
import { locationApi, type Location, type LocationSet } from '@/api/locations'
import { locationLabel } from '@/utils/locations'
import { memberApi, usageApi } from '@/api/resources'
import { workspaceBackupApi, type UpdateBackupSettingsInput, type BackupTestResult } from '@/api/workspaceBackup'
import AppModal from '@/components/AppModal.vue'
import type { Member, Invitation, WorkspaceRole, WorkspaceUsage, WorkspaceLiveSample, CustomRole } from '@/api/types'
import { roleApi } from '@/api/rbac'
import NotificationChannels from '@/views/notifications/Notifications.vue'
import WorkspaceRolesPanel from '@/components/WorkspaceRolesPanel.vue'
import ServiceAccountsPanel from '@/components/ServiceAccountsPanel.vue'
import PortableBackupPanel from '@/components/PortableBackupPanel.vue'
import WorkspaceKeysPanel from '@/components/WorkspaceKeysPanel.vue'
import MigrationOutboundPanel from '@/components/MigrationOutboundPanel.vue'
import { migrationApi, type MigrationStatus } from '@/api/workspaceMigration'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import { useAuthStore } from '@/stores/auth'
import Sparkline from '@/components/Sparkline.vue'
import { copyText } from '@/utils/clipboard'
import { workspaceTrait } from '@/data/workspaceTrait'

const route = useRoute()
const { t } = useI18n()
const router = useRouter()
const ws = useWorkspaceStore()
const notify = useNotificationStore()
const auth = useAuthStore()

const roles: WorkspaceRole[] = ['owner', 'admin', 'developer', 'viewer']
const platformRoles: WorkspaceRole[] = ['owner', 'admin']
type Tab = 'settings' | 'members' | 'service-accounts' | 'roles' | 'usage' | 'backup' | 'portability' | 'migration' | 'encryption' | 'notifications'
const allTabs: { id: Tab; label: string; icon: string; admin?: boolean }[] = [
  { id: 'settings', label: 'wsSettings.tab.general', icon: 'mdi-cog-outline' },
  { id: 'members', label: 'wsSettings.tab.members', icon: 'mdi-account-group-outline' },
  { id: 'service-accounts', label: 'wsSettings.tab.serviceAccounts', icon: 'mdi-robot-outline', admin: true },
  { id: 'roles', label: 'wsSettings.tab.roles', icon: 'mdi-shield-account-outline' },
  { id: 'usage', label: 'wsSettings.tab.usage', icon: 'mdi-gauge' },
  { id: 'backup', label: 'wsSettings.tab.backup', icon: 'mdi-cloud-upload-outline' },
  { id: 'portability', label: 'wsSettings.tab.portability', icon: 'mdi-package-variant-closed' },
  { id: 'migration', label: 'wsSettings.tab.migration', icon: 'mdi-transfer', admin: true },
  { id: 'encryption', label: 'wsSettings.tab.encryption', icon: 'mdi-key-chain-variant', admin: true },
  { id: 'notifications', label: 'wsSettings.tab.notifications', icon: 'mdi-bell-outline' },
]

// Custom roles (for the member role dropdown); empty/ignored when not entitled.
const customRoleList = ref<CustomRole[]>([])
async function loadCustomRoles() {
  try {
    customRoleList.value = (await roleApi.list(wsId.value)).data.data ?? []
  } catch {
    customRoleList.value = []
  }
}

// Current user's built-in role here (for the role matrix's no-escalation hints).
const myRole = computed<WorkspaceRole>(() => {
  const w = ws.workspaces.find((x) => x.id === wsId.value)
  return (w?.role as WorkspaceRole) ?? 'viewer'
})

// Usage vs plan limits.
const usage = ref<WorkspaceUsage | null>(null)
const usageLoading = ref(false)
type UsageKey = keyof Pick<WorkspaceUsage, 'apps' | 'database_instances' | 'cron_jobs' | 'volumes' | 'networks' | 'api_keys' | 'members' | 'runners' | 'cpu_cores' | 'memory_mb' | 'storage_mb' | 'database_cpu_cores' | 'database_memory_mb'>
const usageRows: { key: UsageKey; label: string; unit?: string }[] = [
  { key: 'apps', label: 'wsSettings.row.apps' },
  { key: 'database_instances', label: 'wsSettings.row.dbInstances' },
  { key: 'cron_jobs', label: 'wsSettings.row.cronJobs' },
  { key: 'volumes', label: 'wsSettings.row.volumes' },
  { key: 'networks', label: 'wsSettings.row.networks' },
  { key: 'api_keys', label: 'wsSettings.row.apiKeys' },
  { key: 'members', label: 'wsSettings.row.members' },
  { key: 'runners', label: 'wsSettings.row.runners' },
  { key: 'cpu_cores', label: 'wsSettings.row.cpu', unit: 'wsSettings.unit.cores' },
  { key: 'memory_mb', label: 'wsSettings.row.memory', unit: 'wsSettings.unit.mb' },
  { key: 'database_cpu_cores', label: 'wsSettings.row.dbCpu', unit: 'wsSettings.unit.cores' },
  { key: 'database_memory_mb', label: 'wsSettings.row.dbMemory', unit: 'wsSettings.unit.mb' },
  { key: 'storage_mb', label: 'wsSettings.row.storage', unit: 'wsSettings.unit.mb' },
]
async function loadUsage() {
  if (!wsId.value) return
  usageLoading.value = true
  try {
    usage.value = (await usageApi.get(wsId.value)).data.data
  } catch (e) {
    notify.apiError(e)
  } finally {
    usageLoading.value = false
  }
}
// Overcommitted CPU is measured against what its limits may add up to, not the plan's cores.
const meterCap = (u: { limit: number; allowance?: number }) => u.allowance ?? u.limit
function meterPct(u: { used: number; limit: number; allowance?: number }): number {
  const cap = meterCap(u)
  if (cap < 0 || cap === 0) return cap === 0 ? 100 : 0
  return Math.min(100, Math.round((u.used / cap) * 100))
}
function meterClass(u: { used: number; limit: number; allowance?: number }): string {
  if (u.limit < 0) return ''
  const pct = meterPct(u)
  if (u.used >= meterCap(u)) return 'meter-full'
  if (pct >= 80) return 'meter-warn'
  return ''
}

const live = ref<WorkspaceLiveSample | null>(null)
const liveConnected = ref(false)
let liveES: EventSource | null = null
// Rolling series (seeded from stored history, then appended live) for the tiles' sparklines.
const cpuSeries = ref<number[]>([])
const memSeries = ref<number[]>([])
const SERIES_CAP = 90

function pushSeries(arr: number[], v: number): number[] {
  const next = [...arr, v]
  return next.length > SERIES_CAP ? next.slice(next.length - SERIES_CAP) : next
}

async function startLiveStream() {
  if (!wsId.value || liveES) return
  // Seed the sparklines with stored history so the trend is visible immediately.
  try {
    const pts = (await usageApi.history(wsId.value, '1h')).data.data ?? []
    cpuSeries.value = pts.map((p) => p.cpu_cores)
    memSeries.value = pts.map((p) => p.memory_bytes)
  } catch { /* the stream will fill the series */ }
  liveES = new EventSource(usageApi.liveStreamUrl(wsId.value))
  liveES.onmessage = (ev) => {
    try {
      const s = JSON.parse(ev.data) as WorkspaceLiveSample
      live.value = s
      liveConnected.value = true
      cpuSeries.value = pushSeries(cpuSeries.value, s.cpu_cores)
      memSeries.value = pushSeries(memSeries.value, s.memory_bytes)
    } catch { /* ignore malformed frames */ }
  }
  liveES.onerror = () => { liveConnected.value = false } // EventSource auto-reconnects
}
function stopLiveStream() {
  liveES?.close()
  liveES = null
  liveConnected.value = false
  live.value = null
  cpuSeries.value = []
  memSeries.value = []
}
function fmtBytes(n: number): string {
  if (!n || n < 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = n, i = 0
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++ }
  return `${v < 10 && i > 0 ? v.toFixed(1) : Math.round(v)} ${units[i]}`
}

const wsId = computed(() => Number(route.params.id))
const activeTab = computed<Tab>(() => (route.query.tab as Tab) || 'settings')
function setTab(t: Tab) {
  router.replace({ query: { ...route.query, tab: t } })
}

const isAdmin = computed(() => ws.isWorkspaceAdmin)
const isOwner = computed(() => ws.isWorkspaceOwner)
const tabs = computed(() => allTabs.filter((x) => !x.admin || isAdmin.value))

// `name` is the unique URL/CLI/docker handle; `displayName` is free text.
const form = ref({ displayName: '', name: '', description: '' })
const savingMeta = ref(false)
// The built-in platform workspace cannot be renamed or deleted.
const isSystemWs = ref(false)
const isPrivilegedWs = ref(false)
const wsTrait = computed(() =>
  workspaceTrait({ system: isSystemWs.value, privileged: isPrivilegedWs.value }, t),
)

// Members + invitations
const members = ref<Member[]>([])
// The platform admin role decides these memberships; only service accounts are managed here.
const platformMember = (m: Member) => isSystemWs.value && m.user.kind !== 'service'
const invitations = ref<Invitation[]>([])
const invite = ref<{ email: string; role: WorkspaceRole }>({ email: '', role: 'developer' })
const inviteToken = ref<string | null>(null)

// Backup settings (shared S3 target)
const backup = ref<UpdateBackupSettingsInput>({
  s3_enabled: false,
  s3_endpoint: '',
  s3_bucket: '',
  s3_region: '',
  s3_access_key: '',
  s3_secret_key: '',
  s3_use_ssl: true,
  s3_force_path_style: false,
  database_backup_path: '',
  volume_backup_path: '',
  bundle_path: '',
  bundle_passphrase: '',
  bundle_passphrase_clear: false,
  backup_passphrase: '',
  backup_passphrase_clear: false,
  backup_encryption: '',
  age_recipients: '',
  age_identity: '',
  age_identity_clear: false,
  skip_backup_verify: false,
})
const backupSecretSet = ref(false)
const bundlePassphraseSet = ref(false)
const backupPassphraseSet = ref(false)
const ageIdentitySet = ref(false)
// Kept on screen because it names each prefix written to, which makes a failure actionable.
const backupTest = ref<BackupTestResult | null>(null)
const savingBackup = ref(false)
const testingBackup = ref(false)

async function loadBackup() {
  if (!isAdmin.value) return
  try {
    const s = (await workspaceBackupApi.get(wsId.value)).data.data
    backup.value = {
      s3_enabled: s.s3_enabled,
      s3_endpoint: s.s3_endpoint ?? '',
      s3_bucket: s.s3_bucket ?? '',
      s3_region: s.s3_region ?? '',
      s3_access_key: s.s3_access_key ?? '',
      s3_secret_key: '', // never returned; left blank keeps the stored secret
      s3_use_ssl: s.s3_use_ssl,
      s3_force_path_style: s.s3_force_path_style,
      database_backup_path: s.database_backup_path ?? '',
      volume_backup_path: s.volume_backup_path ?? '',
      bundle_path: s.bundle_path ?? '',
      bundle_passphrase: '', // never returned; left blank keeps the stored one
      bundle_passphrase_clear: false,
      backup_passphrase: '', // never returned; left blank keeps the stored one
      backup_passphrase_clear: false,
      backup_encryption: s.backup_encryption ?? '',
      age_recipients: s.age_recipients ?? '',
      age_identity: '', // never returned; left blank keeps the stored one
      age_identity_clear: false,
      skip_backup_verify: s.skip_backup_verify,
    }
    backupSecretSet.value = s.s3_secret_set
    bundlePassphraseSet.value = s.bundle_passphrase_set
    backupPassphraseSet.value = s.backup_passphrase_set
    ageIdentitySet.value = s.age_identity_set
  } catch (e) {
    notify.apiError(e)
  }
}

// Removing encryption is staged, not immediate: it takes effect on Save, and Undo backs out of it.
function removeEncryption(which: 'bundle' | 'backup') {
  if (which === 'bundle') {
    backup.value.bundle_passphrase = ''
    backup.value.bundle_passphrase_clear = true
  } else {
    backup.value.backup_passphrase = ''
    backup.value.backup_passphrase_clear = true
  }
}

async function saveBackup() {
  if (!isAdmin.value) return
  if (backup.value.s3_enabled && !backup.value.s3_bucket.trim()) {
    notify.error(t('notify.common.anS3BucketIsRequired'))
    return
  }
  savingBackup.value = true
  try {
    const s = (await workspaceBackupApi.update(wsId.value, backup.value)).data.data
    backupSecretSet.value = s.s3_secret_set
    bundlePassphraseSet.value = s.bundle_passphrase_set
    backupPassphraseSet.value = s.backup_passphrase_set
    ageIdentitySet.value = s.age_identity_set
    backup.value.age_identity = ''
    backup.value.age_identity_clear = false
    backup.value.s3_secret_key = ''
    backup.value.bundle_passphrase = ''
    backup.value.bundle_passphrase_clear = false
    backup.value.backup_passphrase = ''
    backup.value.backup_passphrase_clear = false
    notify.success(t('notify.wsSettings.backupSaved'))
  } catch (e) {
    notify.apiError(e)
  } finally {
    savingBackup.value = false
  }
}

async function testBackup() {
  if (!isAdmin.value) return
  testingBackup.value = true
  backupTest.value = null
  try {
    const res = (await workspaceBackupApi.test(wsId.value, backup.value)).data.data
    backupTest.value = res
    if (res.ok) notify.success(res.message)
    else notify.error(res.message)
  } catch (e) {
    notify.apiError(e)
  } finally {
    testingBackup.value = false
  }
}

const locations = ref<Location[]>([])
const defaultLocation = ref('')
const savingLocation = ref(false)
// The organization owns the nodes, so the field states what the workspace runs on instead of a one-value picker.
const locationPinned = ref(false)
const locationPinnedTo = ref('')
const orgLabel = computed(() => locationPinnedTo.value || t('wsSettings.yourOrganization'))
// The organization may own several locations; this is where new resources land.
const pinnedLocation = computed(() =>
  locations.value.length ? locationLabel(locations.value.find((l) => l.default) ?? locations.value[0]) : '—',
)

function applyLocations(set: LocationSet | null | undefined) {
  locations.value = set?.locations ?? []
  locationPinned.value = !!set?.pinned
  locationPinnedTo.value = set?.pinned_to ?? ''
  defaultLocation.value = locations.value.find((l) => l.default)?.name ?? ''
}

async function loadLocations() {
  try {
    applyLocations((await locationApi.list(wsId.value)).data.data)
  } catch {
    applyLocations(null)
  }
}

async function saveDefaultLocation() {
  if (!isAdmin.value) return
  savingLocation.value = true
  try {
    applyLocations((await locationApi.setDefault(wsId.value, defaultLocation.value)).data.data)
    notify.success(t('notify.wsSettings.locationUpdated'))
  } catch (e) {
    notify.apiError(e)
  } finally {
    savingLocation.value = false
  }
}

async function loadWorkspace() {
  const w = ws.workspaces.find((x) => x.id === wsId.value)
  if (w) {
    form.value = { displayName: w.display_name || w.name, name: w.name, description: w.description || '' }
    isSystemWs.value = !!w.system
    isPrivilegedWs.value = !!w.privileged
  } else {
    try {
      const res = (await workspaceApi.get(wsId.value)).data.data
      form.value = { displayName: res.display_name || res.name, name: res.name, description: res.description || '' }
      isSystemWs.value = !!res.system
      isPrivilegedWs.value = !!res.privileged
    } catch (e) {
      notify.apiError(e)
    }
  }
}

async function loadMembers() {
  try {
    members.value = (await memberApi.list(wsId.value)).data.data ?? []
    invitations.value = (await memberApi.invitations(wsId.value)).data.data ?? []
    if (isAdmin.value) loadCustomRoles()
  } catch (e) {
    notify.apiError(e)
  }
}

async function saveMeta() {
  if (!isAdmin.value) return
  savingMeta.value = true
  try {
    await workspaceApi.update(wsId.value, { display_name: form.value.displayName.trim(), description: form.value.description.trim() })
    await ws.fetchWorkspaces()
    notify.success(t('notify.wsSettings.updated'))
  } catch (e) {
    notify.apiError(e)
  } finally {
    savingMeta.value = false
  }
}

// Separate endpoint: renaming changes the workspace's URLs and its `docker login` handle.
const savingName = ref(false)
const currentName = computed(() => ws.workspaces.find((x) => x.id === wsId.value)?.name ?? form.value.name)
const nameDirty = computed(() => form.value.name.trim() !== '' && form.value.name.trim() !== currentName.value)

async function saveName() {
  if (!isAdmin.value || isSystemWs.value || !nameDirty.value) return
  savingName.value = true
  try {
    const updated = (await workspaceApi.updateName(wsId.value, form.value.name.trim())).data.data
    form.value.name = updated.name
    await ws.fetchWorkspaces()
    notify.success(t('notify.wsSettings.nameUpdated'))
  } catch (e) {
    notify.apiError(e)
  } finally {
    savingName.value = false
  }
}

// --- Workspace deletion (type-to-confirm + live teardown progress) ---
const deleteModalOpen = ref(false)
const confirmName = ref('')
const deletionJob = ref<DeletionJob | null>(null)
let deletionES: EventSource | null = null

// The name must be typed exactly to arm the delete button (GitHub-style guard).
const deleteArmed = computed(() => confirmName.value.trim() === form.value.name.trim())

function openDeleteModal() {
  if (!isOwner.value) return
  confirmName.value = ''
  deletionJob.value = null
  deleteModalOpen.value = true
}

function closeDeleteModal() {
  // Never abandon an in-flight teardown by closing the dialog.
  if (deletionJob.value?.status === 'running') return
  deleteModalOpen.value = false
  stopDeletionStream()
}

function stopDeletionStream() {
  deletionES?.close()
  deletionES = null
}

// Icon + state per stepper row.
function stepIcon(status: string): string {
  switch (status) {
    case 'done': return 'mdi-check-circle'
    case 'error': return 'mdi-alert-circle'
    case 'active': return 'mdi-loading mdi-spin'
    default: return 'mdi-circle-outline'
  }
}

async function confirmDelete() {
  if (!isOwner.value || !deleteArmed.value || deletionJob.value) return
  try {
    const job = (await workspaceApi.startDeletion(wsId.value)).data.data
    deletionJob.value = job // switches the modal to the progress view
    if (job.status !== 'running') onDeletionDone(job)
    else startDeletionStream(job.id)
  } catch (e) {
    notify.apiError(e, t('notify.wsSettings.deleteStartFailed'))
  }
}

function startDeletionStream(jobId: string) {
  stopDeletionStream()
  deletionES = new EventSource(workspaceApi.deletionJobEventsUrl(wsId.value, jobId))
  deletionES.onmessage = (ev) => {
    let msg: { type?: string; data?: DeletionJob }
    try { msg = JSON.parse(ev.data) } catch { return } // ignore keep-alives
    if (msg.type === 'job' && msg.data) {
      deletionJob.value = msg.data
      if (msg.data.status !== 'running') {
        stopDeletionStream()
        onDeletionDone(msg.data)
      }
    }
  }
  // EventSource auto-reconnects and the server re-sends the current snapshot.
}

async function onDeletionDone(job: DeletionJob) {
  if (job.status === 'succeeded') {
    notify.success(t('notify.wsSettings.deleted'))
    deleteModalOpen.value = false
    await ws.fetchWorkspaces()
    router.push('/workspaces')
  } else {
    notify.error(job.error || t('notify.wsSettings.deleteFailed'))
  }
}

onUnmounted(stopDeletionStream)
onUnmounted(stopLiveStream)

async function sendInvite() {
  if (!invite.value.email.trim()) return
  try {
    const res = (await memberApi.invite(wsId.value, invite.value.email.trim(), invite.value.role)).data.data
    // The API returns the token only when it could not be mailed; then the link is the only way in.
    inviteToken.value = res.token ? `${window.location.origin}/invitations/accept?token=${encodeURIComponent(res.token)}` : null
    invite.value.email = ''
    if (res.email_sent) notify.success(t('notify.wsSettings.inviteEmailed', { email: res.email }))
    else notify.success(t('notify.wsSettings.inviteCreated'))
    loadMembers()
  } catch (e) {
    notify.apiError(e)
  }
}
async function changeRole(userId: number, value: string) {
  try {
    // A "custom:<id>" value assigns a custom role; anything else is a built-in role.
    if (value.startsWith('custom:')) {
      await roleApi.assignMember(wsId.value, userId, Number(value.slice(7)))
    } else {
      await memberApi.updateRole(wsId.value, userId, value)
    }
    notify.success(t('notify.wsSettings.roleUpdated'))
    loadMembers()
  } catch (e) {
    notify.apiError(e)
    loadMembers()
  }
}
const pendingRemoveMember = ref<{ id: number; name: string } | null>(null)
const removingMember = ref(false)
function removeMember(userId: number, name: string) {
  pendingRemoveMember.value = { id: userId, name }
}
async function confirmRemoveMember() {
  if (!pendingRemoveMember.value) return
  removingMember.value = true
  try {
    await memberApi.remove(wsId.value, pendingRemoveMember.value.id)
    notify.success(t('notify.wsSettings.memberRemoved'))
    pendingRemoveMember.value = null
    loadMembers()
  } catch (e) {
    notify.apiError(e)
  } finally {
    removingMember.value = false
  }
}

const pendingRevokeInvite = ref<{ id: number; email: string } | null>(null)
const revokingInvite = ref(false)
async function confirmRevokeInvite() {
  if (!pendingRevokeInvite.value) return
  revokingInvite.value = true
  try {
    await memberApi.revokeInvite(wsId.value, pendingRevokeInvite.value.id)
    notify.success(t('notify.wsSettings.invitationRevoked'))
    pendingRevokeInvite.value = null
    loadMembers()
  } catch (e) {
    notify.apiError(e)
  } finally {
    revokingInvite.value = false
  }
}

async function copyToken() {
  if (!inviteToken.value) return
  if (await copyText(inviteToken.value)) notify.success(t('notify.wsSettings.tokenCopied'))
  else notify.error(t('notify.workspaceSettings.copyFailedSelectAndCopy'))
}

const migrationStatus = ref<MigrationStatus | null>(null)
async function loadMigrationStatus() {
  if (migrationStatus.value) return
  try {
    migrationStatus.value = (await migrationApi.status()).data.data
  } catch (e) {
    notify.apiError(e)
  }
}

function loadTab(tab: Tab) {
  // Only the usage tab needs the live stream; tear it down when leaving.
  if (tab !== 'usage') stopLiveStream()
  // Both tabs state where the workspace runs, and a deep link opens either one first.
  if (tab === 'settings' || tab === 'usage') loadLocations()
  // The page title reads the workspace on every tab.
  if (tab === 'settings' || !form.value.name) loadWorkspace()
  if (tab === 'members') loadMembers()
  else if (tab === 'usage') { loadUsage(); startLiveStream() }
  else if (tab === 'backup') loadBackup()
  else if (tab === 'migration') loadMigrationStatus()
}

onMounted(async () => {
  if (!ws.loaded) await ws.fetchWorkspaces().catch(() => {})
  // Align the active workspace context with the page being viewed.
  if (wsId.value && ws.currentWorkspaceId !== wsId.value) ws.setWorkspace(wsId.value)
  loadTab(activeTab.value)
})
watch(activeTab, (t) => loadTab(t))
</script>

<template>
  <div>
    <div class="page-header">
      <div>
        <button class="btn btn-ghost btn-sm" @click="router.push('/workspaces')">
          <span class="mdi mdi-arrow-left"></span>{{ $t('wsSettings.workspaces') }}</button>
        <div class="ws-title">
          <div class="ws-title-avatar" :class="wsTrait ? `ws-title-avatar-${wsTrait.key}` : ''"
            :title="wsTrait?.title">
            <span v-if="wsTrait" class="mdi" :class="wsTrait.icon" role="img" :aria-label="wsTrait.label"></span>
            <template v-else>{{ (form.displayName || form.name || 'W').charAt(0).toUpperCase() }}</template>
          </div>
          <div class="ws-title-text">
            <h1>
              {{ form.displayName || form.name || $t('apiKeys.workspace') }}
              <span v-if="wsTrait" class="badge" :class="wsTrait.badgeClass" :title="wsTrait.title">
                <span class="mdi" :class="wsTrait.icon"></span>{{ wsTrait.label }}</span>
            </h1>
            <div v-if="form.name" class="ws-title-handle mono">{{ form.name }}</div>
          </div>
        </div>
      </div>
    </div>

    <div class="tabs">
      <button v-for="item in tabs" :key="item.id" class="tab" :class="{ active: activeTab === item.id }" @click="setTab(item.id)">
        <span class="mdi" :class="item.icon"></span> {{ $t(item.label) }}
      </button>
    </div>

    <!-- General -->
    <div v-if="activeTab === 'settings'" class="card">
      <div class="card-header"><h2>{{ $t('wsSettings.general') }}</h2></div>
      <div class="card-body">
        <div class="form-group">
          <label class="form-label">{{ $t('oauth.workspaceId') }}</label>
          <code class="ws-id mono">{{ wsId }}</code>
        </div>
        <div class="form-group">
          <label class="form-label">{{ $t('oauth.displayName') }}</label>
          <input v-model="form.displayName" class="form-input" :disabled="!isAdmin || isSystemWs" :aria-label="$t('oauth.displayName')" style="max-width: 420px" />
          <p class="text-muted text-sm" style="margin-top: 4px">{{ $t('wsSettings.displayNameHint') }} <template v-if="isSystemWs">{{ $t('wsSettings.systemNameLocked') }}</template>
          </p>
        </div>
        <div class="form-group">
          <label class="form-label">{{ $t('apps.form.name') }}</label>
          <div class="slug-row">
            <input
              v-model="form.name"
              class="form-input mono"
              :disabled="!isAdmin || isSystemWs"
              placeholder="my-workspace"
              autocomplete="off"
              spellcheck="false"
              :aria-label="$t('apps.form.name')"
              style="max-width: 420px"
            />
            <button
              v-if="isAdmin && !isSystemWs"
              class="btn btn-secondary"
              :disabled="savingName || !nameDirty"
              @click="saveName"
            >
              {{ savingName ? $t('action.saving') : $t('wsSettings.changeName') }}
            </button>
          </div>
          <p class="text-muted text-sm" style="margin-top: 4px">
            <i18n-t keypath="wsSettings.handleHint" tag="span">
              <template #docker><code>docker login</code></template>
              <template #warning><strong>{{ $t('wsSettings.changingItUpdatesEveryUrl') }}</strong></template>
            </i18n-t> <template v-if="isSystemWs">{{ $t('wsSettings.theSystemWorkspaceNameIs') }}</template>
          </p>
        </div>
        <div v-if="locationPinned" class="form-group">
          <label class="form-label">{{ $t('wsSettings.defaultLocation') }}</label>
          <div class="slug-row">
            <select class="form-select" disabled :aria-label="$t('wsSettings.defaultLocation')" style="max-width: 420px">
              <option>{{ pinnedLocation }}</option>
            </select>
            <span class="badge badge-success"><span class="mdi mdi-shield-check"></span>{{ $t('wsSettings.dedicatedNodes') }}</span>
          </div>
          <p class="form-hint">{{ $t('wsSettings.dedicatedNodesHint', { org: orgLabel }) }}</p>
        </div>
        <div v-else-if="locations.length > 1" class="form-group">
          <label class="form-label">{{ $t('wsSettings.defaultLocation') }}</label>
          <div class="slug-row">
            <select v-model="defaultLocation" class="form-select" :disabled="!isAdmin" :aria-label="$t('wsSettings.defaultLocation')" style="max-width: 420px">
              <option v-for="l in locations" :key="l.id" :value="l.name">{{ locationLabel(l) }}</option>
            </select>
            <button v-if="isAdmin" class="btn btn-secondary" :disabled="savingLocation" @click="saveDefaultLocation">
              {{ savingLocation ? $t('action.saving') : $t('wsSettings.setDefault') }}
            </button>
          </div>
          <p class="text-muted text-sm" style="margin-top: 4px">{{ $t('wsSettings.defaultLocationHint') }}</p>
        </div>
        <div class="form-group">
          <label class="form-label">{{ $t('plans.description') }}</label>
          <textarea v-model="form.description" class="form-textarea" :disabled="!isAdmin"
            :placeholder="$t('wsSettings.descriptionPlaceholder')" :aria-label="$t('plans.description')" style="line-height: 1.5;"></textarea>

        </div>
        <button v-if="isAdmin" class="btn btn-primary" :disabled="savingMeta" @click="saveMeta">
          {{ savingMeta ? $t('action.saving') : $t('profile.saveChanges') }}
        </button>
        <p v-else class="text-muted text-sm">{{ $t('wsSettings.needAdminSettings') }}</p>
      </div>
      <template v-if="isOwner && !isSystemWs">
        <div class="card card-danger mt-4">
          <div class="card-header danger-header">
            <div class="flex items-center gap-2">
              <h2>{{ $t('wsSettings.dangerZone') }}</h2>
            </div>
          </div>

          <div class="card-body card-body-danger">
            <div class="danger-info">
              <div class="danger-title">{{ $t('wsSettings.deleteThisWorkspace') }}</div>
              <div class="text-muted text-sm">{{ $t('wsSettings.deleteHint') }}</div>
            </div>

            <button class="btn btn-danger btn-sm" @click="openDeleteModal">{{ $t('wsSettings.deleteWorkspace') }}</button>
          </div>
        </div>
      </template>
    </div>

    <!-- Members -->
    <template v-else-if="activeTab === 'members'">
      <div class="card mb-4">
        <div class="card-header"><h2>{{ $t('wsSettings.members') }}</h2></div>
        <div v-if="isSystemWs" class="card-body" style="padding-bottom: 0">
          <div class="app-banner app-banner--info">
            <span class="mdi mdi-shield-account-outline app-banner-icon"></span>
            <div class="app-banner-content"><p class="app-banner-text">{{ $t('wsSettings.systemMembersNote') }}</p></div>
          </div>
        </div>
        <div class="table-wrapper">
          <table>
            <thead><tr><th>{{ $t('wsSettings.member') }}</th><th>{{ $t('wsSettings.role') }}</th><th></th></tr></thead>
            <tbody>
              <tr v-for="m in members" :key="m.id">
                <td>
                  <div class="cell-id">
                    <span class="avatar avatar-sm">{{ m.user.name.charAt(0).toUpperCase() }}</span>
                    <span class="cell-text">
                      <span class="cell-title">
                        {{ m.user.name }}
                        <span v-if="m.user.kind === 'service'" class="badge badge-neutral sa-badge" :title="$t('wsSettings.serviceAccountHint')">
                          <span class="mdi mdi-robot-outline"></span>{{ $t('wsSettings.serviceAccount') }}</span>
                        <span v-if="m.managed_by === 'platform-admin'" class="badge badge-info sa-badge">{{ $t('wsSettings.platformAdminBadge') }}</span>
                        <span v-else-if="m.managed_by" class="badge badge-info sa-badge">{{ $t('operator.managedBy', { provider: m.managed_by }) }}</span>
                      </span>
                      <span class="cell-sub">{{ m.user.kind === 'service' && m.user.username ? '@' + m.user.username : m.user.email }}</span>
                    </span>
                  </div>
                </td>
                <td>
                  <select v-if="isAdmin" class="form-select" style="max-width: 170px" :aria-label="$t('wsSettings.memberRole')" :value="m.custom_role_id ? 'custom:' + m.custom_role_id : m.role" @change="changeRole(m.user_id, ($event.target as HTMLSelectElement).value)">
                    <option v-for="r in (platformMember(m) ? platformRoles : m.user.kind === 'service' ? roles.filter((x) => x !== 'owner') : roles)" :key="r" :value="r">{{ r }}</option>
                    <optgroup v-if="customRoleList.length && !platformMember(m)" :label="$t('wsSettings.customRoles')">
                      <option v-for="cr in customRoleList" :key="cr.id" :value="'custom:' + cr.id">{{ cr.name }}</option>
                    </optgroup>
                  </select>
                  <span v-else class="badge badge-neutral">{{ m.custom_role_id ? (customRoleList.find((c) => c.id === m.custom_role_id)?.name ?? m.role) : m.role }}</span>
                </td>
                <td class="text-right">
                  <button v-if="isAdmin && m.role !== 'owner' && !platformMember(m)" class="btn-icon btn-icon-danger" :title="$t('action.remove')" :aria-label="$t('action.remove')" @click="removeMember(m.user_id, m.user.name)">
                    <span class="mdi mdi-account-remove-outline"></span>
                  </button>
                </td>
              </tr>
              <tr v-if="members.length === 0"><td colspan="3" class="text-center text-muted">{{ $t('wsSettings.noMembers') }}</td></tr>
            </tbody>
          </table>
        </div>
      </div>

      <div v-if="isAdmin && !isSystemWs" class="card">
        <div class="card-header"><h2>{{ $t('wsSettings.inviteAMember') }}</h2></div>
        <div class="card-body">
          <form class="invite-form" @submit.prevent="sendInvite">
            <input v-model="invite.email" type="email" class="form-input" placeholder="email@example.com" :aria-label="$t('wsSettings.inviteeEmail')" required />
            <select v-model="invite.role" class="form-select" :aria-label="$t('wsSettings.inviteeRole')">
              <option v-for="r in roles" :key="r" :value="r">{{ r }}</option>
            </select>
            <button class="btn btn-primary">{{ $t('wsSettings.sendInvite') }}</button>
          </form>

          <div v-if="inviteToken" class="app-banner app-banner--info mb-4" style="margin-top: 16px">
            <span class="mdi mdi-ticket-confirmation-outline app-banner-icon"></span>
            <div class="app-banner-content">
              <p class="app-banner-title">{{ $t('wsSettings.invitationToken') }}</p>
              <p class="app-banner-text">{{ $t('wsSettings.inviteTokenHint') }}</p>
              <div class="code-block" style="margin-top: 8px">{{ inviteToken }}</div>
            </div>
            <div class="app-banner-actions">
              <button class="app-banner-btn" @click="copyToken">{{ $t('wsSettings.copy') }}</button>
            </div>
          </div>

          <div v-if="invitations.length" style="margin-top: 16px">
            <div class="form-label">{{ $t('wsSettings.pendingInvitations') }}</div>
            <div class="table-wrapper">
              <table>
                <tbody>
                  <tr v-for="i in invitations" :key="i.id">
                    <td>{{ i.email }}</td>
                    <td><span class="badge badge-neutral">{{ i.role }}</span></td>
                    <td class="text-right cell-sub">{{ i.status }}</td>
                    <td v-if="isAdmin" class="text-right" style="width: 1%">
                      <button class="btn-icon btn-icon-danger" :title="$t('action.revoke')" :aria-label="$t('action.revoke')" @click="pendingRevokeInvite = { id: i.id, email: i.email }">
                        <span class="mdi mdi-close-circle-outline"></span>
                      </button>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
        </div>
      </div>
    </template>

    <ServiceAccountsPanel v-else-if="activeTab === 'service-accounts' && isAdmin" :ws-id="wsId" @changed="loadMembers" />

    <!-- Custom roles -->
    <WorkspaceRolesPanel v-else-if="activeTab === 'roles'" :ws-id="wsId" :my-role="myRole" @changed="loadCustomRoles" />

    <!-- Usage vs plan limits -->
    <template v-else-if="activeTab === 'usage'">
      <!-- Shown only when the organization owns its nodes; otherwise there is nothing to contrast with. -->
      <div v-if="locationPinned" class="dedicated-note">
        <span class="mdi mdi-shield-check"></span>
        <span>{{ $t('wsSettings.dedicatedNodesChip', { org: orgLabel, location: pinnedLocation }) }}</span>
      </div>
      <!-- Live usage: actual consumption across running containers (SSE) -->
      <div class="card" style="margin-bottom: 16px">
        <div class="card-header">
          <h2>{{ $t('wsSettings.liveUsage') }}</h2>
          <span class="badge" :class="liveConnected ? 'badge-success' : 'badge-neutral'">
            <span class="mdi" :class="liveConnected ? 'mdi-access-point' : 'mdi-access-point-off'"></span>
            {{ liveConnected ? $t('dashboard.resources.live') : $t('dashboard.resources.connecting') }}
          </span>
        </div>
        <div class="card-body">
          <p class="text-muted text-sm" style="margin-bottom: 16px">{{ $t('wsSettings.liveUsageHint') }}</p>
          <div class="live-grid">
            <div class="live-stat">
              <span class="live-value">{{ (live?.cpu_cores ?? 0).toFixed(2) }}</span>
              <span class="live-label">{{ $t('databases.form.cpu') }}</span>
              <span class="live-sub" v-if="usage && usage.cpu_cores.limit >= 0">{{ $t('wsSettings.limitValue', { value: usage.cpu_cores.limit }) }}</span>
              <Sparkline :values="cpuSeries" :width="180" :height="34" stroke="var(--primary-500)" class="live-spark" />
            </div>
            <div class="live-stat">
              <span class="live-value">{{ fmtBytes(live?.memory_bytes ?? 0) }}</span>
              <span class="live-label">{{ $t('wsSettings.memory') }}</span>
              <span class="live-sub" v-if="usage && usage.memory_mb.limit >= 0">{{ $t('wsSettings.limitValue', { value: `${usage.memory_mb.limit} MB` }) }}</span>
              <Sparkline :values="memSeries" :width="180" :height="34" stroke="var(--info-500, #0ea5e9)" class="live-spark" />
            </div>
            <div class="live-stat">
              <span class="live-value">{{ live?.containers ?? 0 }}</span>
              <span class="live-label">{{ $t('wsSettings.containers') }}</span>
            </div>
            <div class="live-stat">
              <span class="live-value">{{ fmtBytes(live?.net_rx_bytes ?? 0) }} / {{ fmtBytes(live?.net_tx_bytes ?? 0) }}</span>
              <span class="live-label">{{ $t('wsSettings.netRxTx') }}</span>
            </div>
          </div>
        </div>
      </div>

      <div class="card">
        <div class="card-header">
          <h2>{{ $t('wsSettings.usage') }}</h2>
          <span v-if="usage" class="badge" :class="usage.enforced ? 'badge-success' : 'badge-neutral'">
            {{ usage.enforced ? $t('wsSettings.enforced') : $t('wsSettings.notEnforced') }}
          </span>
        </div>
        <div v-if="usageLoading && !usage" class="card-body"><span class="spinner"></span></div>
        <div v-else-if="usage" class="card-body">
          <p class="text-muted text-sm" style="margin-bottom: 16px">
            <i18n-t keypath="wsSettings.planLine" tag="span"><template #plan><strong>{{ usage.plan_name || $t('wsSettings.noPlan') }}</strong></template></i18n-t>
            <span v-if="!usage.enforced"> {{ $t('wsSettings.limitsAreShownForReference') }}</span>
          </p>
          <div v-for="row in usageRows" :key="row.key" class="meter">
            <div class="meter-head">
              <span>{{ $t(row.label) }}</span>
              <span class="meter-count">{{ usage[row.key].used }} / {{ usage[row.key].limit < 0 ? '∞' : meterCap(usage[row.key]) }}{{ row.unit ? ' ' + $t(row.unit) : '' }}</span>
            </div>
            <p v-if="usage[row.key].allowance" class="form-hint" style="margin: 2px 0 0">
              {{ $t('wsSettings.cpuShared', { cores: usage[row.key].limit, allowance: usage[row.key].allowance }) }}
            </p>
            <div class="meter-track">
              <div class="meter-fill" :class="meterClass(usage[row.key])" :style="{ width: meterPct(usage[row.key]) + '%' }"></div>
            </div>
          </div>

          <p v-if="usage.apps_without_limits" class="form-hint text-warning" style="margin-top: -4px">
            <span class="mdi mdi-alert-outline"></span> {{ $t('wsSettings.appsWithoutLimits', usage.apps_without_limits) }}
          </p>

          <div class="meter meter-flat">
            <div class="meter-head">
              <span>{{ $t('planDetail.field.dbsPerInstance') }}</span>
              <span class="meter-count">{{ usage.limits.max_databases_per_instance < 0 ? '∞' : usage.limits.max_databases_per_instance }}</span>
            </div>
          </div>

          <div class="caps">
            <span class="text-muted text-sm">{{ $t('wsSettings.capabilities') }}</span>
            <span class="badge" :class="usage.capabilities.custom_tls ? 'badge-success' : 'badge-neutral'">{{ $t('wsSettings.customTls') }}</span>
            <span class="badge" :class="usage.capabilities.privileged_host_mounts ? 'badge-success' : 'badge-neutral'">{{ $t('wsSettings.privilegedHostMounts') }}</span>
            <span class="badge" :class="usage.capabilities.shell_exec ? 'badge-success' : 'badge-neutral'">{{ $t('wsSettings.shellAccess') }}</span>
            <span class="badge" :class="usage.capabilities.shared_storage ? 'badge-success' : 'badge-neutral'">{{ $t('plans.sharedStorage') }}</span>
            <span class="badge" :class="usage.capabilities.dns_providers ? 'badge-success' : 'badge-neutral'">{{ $t('wsSettings.dnsProviders') }}</span>
            <span
              class="badge"
              :class="usage.limits.security_profile === 'restricted' ? 'badge-info' : 'badge-neutral'"
              :title="usage.limits.security_profile === 'restricted'
                ? $t('wsSettings.securityRestrictedHint')
                : $t('wsSettings.securityDefaultHint')"
            >
              {{ $t('wsSettings.securityBadge', { profile: usage.limits.security_profile === 'restricted' ? $t('wsSettings.securityRestricted') : $t('wsSettings.securityDefault') }) }}
            </span>
          </div>
        </div>
      </div>
    </template>

    <!-- Backup (shared S3 target) -->
    <template v-else-if="activeTab === 'backup'">
      <div v-if="!isAdmin" class="card">
        <div class="card-body">
          <p class="text-muted text-sm">{{ $t('wsSettings.needAdminBackups') }}</p>
        </div>
      </div>
      <div v-else class="card">
        <div class="card-header">
          <div>
            <h2>{{ $t('wsSettings.s3BackupTarget') }}</h2>
            <p class="text-muted text-sm" style="margin: 4px 0 0">{{ $t('wsSettings.s3Hint') }}</p>
          </div>
        </div>
        <div class="card-body">
          <label class="toggle-row">
            <input v-model="backup.s3_enabled" type="checkbox" />
            <span>{{ $t('wsSettings.enableS3BackupsForThis') }}</span>
          </label>

          <fieldset class="backup-fields" :disabled="!backup.s3_enabled">
            <div class="form-grid">
              <div class="form-group">
                <label class="form-label">{{ $t('wsSettings.bucket') }}</label>
                <input v-model="backup.s3_bucket" class="form-input" placeholder="my-backups" :aria-label="$t('wsSettings.bucket')" />
              </div>
              <div class="form-group">
                <label class="form-label">{{ $t('wsSettings.region') }}</label>
                <input v-model="backup.s3_region" class="form-input" placeholder="us-east-1" :aria-label="$t('wsSettings.region')" />
              </div>
            </div>

            <div class="form-group">
              <label class="form-label">{{ $t('wsSettings.endpoint') }} <span class="text-muted">{{ $t('wsSettings.optionalForS3Compatible') }}</span></label>
              <input v-model="backup.s3_endpoint" class="form-input" placeholder="https://s3.amazonaws.com" :aria-label="$t('wsSettings.endpoint')" />
            </div>

            <div class="form-grid">
              <div class="form-group">
                <label class="form-label">{{ $t('wsSettings.accessKey') }}</label>
                <input v-model="backup.s3_access_key" class="form-input" autocomplete="off" :aria-label="$t('wsSettings.accessKey')" />
              </div>
              <div class="form-group">
                <label class="form-label">{{ $t('wsSettings.secretKey') }}</label>
                <input
                  v-model="backup.s3_secret_key"
                  class="form-input"
                  type="password"
                  autocomplete="new-password"
                  :placeholder="backupSecretSet ? $t('wsSettings.secretSet') : ''"
                  :aria-label="$t('wsSettings.secretKey')"
                />
              </div>
            </div>

            <div class="form-grid">
              <div class="form-group">
                <label class="form-label">{{ $t('wsSettings.databaseBackupPath') }}</label>
                <input v-model="backup.database_backup_path" class="form-input" placeholder="backups/databases" :aria-label="$t('wsSettings.databaseBackupPath')" />
              </div>
              <div class="form-group">
                <label class="form-label">{{ $t('wsSettings.volumeBackupPath') }}</label>
                <input v-model="backup.volume_backup_path" class="form-input" placeholder="backups/volumes" :aria-label="$t('wsSettings.volumeBackupPath')" />
              </div>
            </div>

            <div class="form-grid">
              <div class="form-group">
                <label class="form-label">{{ $t('wsSettings.databaseBackupPassphrase') }} <span class="text-muted">{{ backupPassphraseSet ? $t('wsSettings.encryptionOn') : $t('wsSettings.encryptionOff') }}</span>
                </label>
                <template v-if="!backup.backup_passphrase_clear">
                  <input
                    v-model="backup.backup_passphrase"
                    class="form-input"
                    type="password"
                    autocomplete="new-password"
                    :placeholder="backupPassphraseSet ? $t('wsSettings.secretSet') : $t('wsSettings.optionalAtLeast12')"
                    :aria-label="$t('wsSettings.databaseBackupPassphrase')"
                  />
                  <p class="text-muted text-sm" style="margin: 6px 0 0">{{ $t('wsSettings.dbPassphraseHint') }}</p>
                  <button
                    v-if="backupPassphraseSet"
                    type="button"
                    class="btn btn-ghost btn-sm remove-encryption"
                    @click="removeEncryption('backup')"
                  >
                    <span class="mdi mdi-lock-open-variant-outline"></span>{{ $t('wsSettings.removeEncryption') }}
                  </button>
                </template>
                <div v-else class="encryption-removed" role="status">
                  <span class="mdi mdi-alert-outline"></span>
                  <span>{{ $t('wsSettings.dbEncryptionWillBeRemoved') }}</span>
                  <button type="button" class="btn btn-ghost btn-sm" @click="backup.backup_passphrase_clear = false">{{ $t('wsSettings.undo') }}</button>
                </div>
              </div>
            </div>

            <div class="form-grid">
              <div class="form-group">
                <label class="form-label">{{ $t('wsSettings.backupEncryption') }}</label>
                <select v-model="backup.backup_encryption" class="form-input" :aria-label="$t('wsSettings.backupEncryption')">
                  <option value="">{{ $t('wsSettings.encryptionGpg') }}</option>
                  <option value="age">{{ $t('wsSettings.encryptionAge') }}</option>
                </select>
                <p class="text-muted text-sm" style="margin: 6px 0 0">{{ $t('wsSettings.backupEncryptionHint') }}</p>
              </div>
              <div class="form-group">
                <label class="toggle-row">
                  <input v-model="backup.skip_backup_verify" type="checkbox" :true-value="false" :false-value="true" />
                  <span>{{ $t('wsSettings.verifyAfterBackup') }}</span>
                </label>
                <p class="text-muted text-sm" style="margin: 6px 0 0">{{ $t('wsSettings.verifyAfterBackupHint') }}</p>
              </div>
            </div>

            <div v-if="backup.backup_encryption === 'age'" class="form-grid">
              <div class="form-group">
                <label class="form-label">{{ $t('wsSettings.ageRecipients') }}</label>
                <textarea v-model="backup.age_recipients" class="form-input" rows="3" spellcheck="false"
                  placeholder="age1…" :aria-label="$t('wsSettings.ageRecipients')"></textarea>
                <p class="text-muted text-sm" style="margin: 6px 0 0">{{ $t('wsSettings.ageRecipientsHint') }}</p>
              </div>
              <div class="form-group">
                <label class="form-label">{{ $t('wsSettings.ageIdentity') }} <span class="text-muted">{{ ageIdentitySet ? $t('wsSettings.secretSet') : $t('wsSettings.ageIdentityOptional') }}</span></label>
                <template v-if="!backup.age_identity_clear">
                  <textarea v-model="backup.age_identity" class="form-input" rows="3" autocomplete="off" spellcheck="false"
                    placeholder="AGE-SECRET-KEY-1…" :aria-label="$t('wsSettings.ageIdentity')"></textarea>
                  <p class="text-muted text-sm" style="margin: 6px 0 0">{{ $t('wsSettings.ageIdentityHint') }}</p>
                  <button v-if="ageIdentitySet" type="button" class="btn btn-ghost btn-sm remove-encryption" @click="backup.age_identity_clear = true">
                    <span class="mdi mdi-key-remove"></span>{{ $t('wsSettings.removeAgeIdentity') }}
                  </button>
                </template>
                <div v-else class="encryption-removed" role="status">
                  <span class="mdi mdi-alert-outline"></span>
                  <span>{{ $t('wsSettings.ageIdentityWillBeRemoved') }}</span>
                  <button type="button" class="btn btn-ghost btn-sm" @click="backup.age_identity_clear = false">{{ $t('wsSettings.undo') }}</button>
                </div>
              </div>
            </div>

            <div class="form-grid">
              <div class="form-group">
                <label class="form-label">{{ $t('wsSettings.bundlePath') }} <span class="text-muted">{{ $t('wsSettings.portableBackups') }}</span></label>
                <input v-model="backup.bundle_path" class="form-input" placeholder="bundles" :aria-label="$t('wsSettings.bundlePath')" />
              </div>
              <div class="form-group">
                <label class="form-label">{{ $t('wsSettings.bundlePassphrase') }} <span class="text-muted">{{ bundlePassphraseSet ? $t('wsSettings.encryptionOn') : $t('wsSettings.encryptionOff') }}</span></label>
                <template v-if="!backup.bundle_passphrase_clear">
                  <input
                    v-model="backup.bundle_passphrase"
                    class="form-input"
                    type="password"
                    autocomplete="new-password"
                    :placeholder="bundlePassphraseSet ? $t('wsSettings.secretSet') : $t('wsSettings.optionalAtLeast12')"
                    :aria-label="$t('wsSettings.bundlePassphrase')"
                  />
                  <p class="text-muted text-sm" style="margin: 6px 0 0">{{ $t('wsSettings.bundlePassphraseHint') }}</p>
                  <button
                    v-if="bundlePassphraseSet"
                    type="button"
                    class="btn btn-ghost btn-sm remove-encryption"
                    @click="removeEncryption('bundle')"
                  >
                    <span class="mdi mdi-lock-open-variant-outline"></span>{{ $t('wsSettings.removeEncryption') }}
                  </button>
                </template>
                <div v-else class="encryption-removed" role="status">
                  <span class="mdi mdi-alert-outline"></span>
                  <span>{{ $t('wsSettings.bundleEncryptionWillBeRemoved') }}</span>
                  <button type="button" class="btn btn-ghost btn-sm" @click="backup.bundle_passphrase_clear = false">{{ $t('wsSettings.undo') }}</button>
                </div>
              </div>
            </div>

            <div class="toggle-list">
              <label class="toggle-row">
                <input v-model="backup.s3_use_ssl" type="checkbox" />
                <span>{{ $t('wsSettings.useSslHttps') }}</span>
              </label>
              <label class="toggle-row">
                <input v-model="backup.s3_force_path_style" type="checkbox" />
                <span>{{ $t('wsSettings.pathStyle') }}</span>
              </label>
            </div>
          </fieldset>

          <div class="backup-actions">
            <button class="btn btn-primary" :disabled="savingBackup" @click="saveBackup">
              {{ savingBackup ? $t('action.saving') : $t('wsSettings.saveSettings') }}
            </button>
            <button class="btn btn-secondary" :disabled="testingBackup || !backup.s3_enabled" @click="testBackup">
              {{ testingBackup ? $t('wsSettings.testing') : $t('ldap.testConnection') }}
            </button>
          </div>

          <!-- A connection test that only says "looks valid" is one nobody can act on. -->
          <div v-if="backupTest" class="test-result" :class="backupTest.ok ? 'test-ok' : 'test-failed'">
            <p class="test-headline">
              <span class="mdi" :class="backupTest.ok ? 'mdi-check-circle-outline' : 'mdi-alert-circle-outline'"></span>
              {{ backupTest.message }}
            </p>
            <ul class="test-checks">
              <li v-for="c in backupTest.checks" :key="c.prefix">
                <span class="mdi" :class="c.error ? 'mdi-close' : 'mdi-check'"></span>
                <code>{{ c.prefix || $t('wsSettings.bucketRoot') }}</code>
                <span v-if="c.error" class="text-muted"> — {{ c.error }}</span>
                <span v-else-if="!c.removed" class="text-muted"> {{ $t('wsSettings.probeNotDeletable') }}</span>
                <span v-else class="text-muted"> {{ $t('wsSettings.probeOk') }}</span>
              </li>
            </ul>
          </div>
        </div>
      </div>
    </template>

    <!-- Portability (export/restore the whole workspace as a bundle) -->
    <template v-else-if="activeTab === 'portability'">
      <div v-if="!isAdmin" class="card">
        <div class="card-body">
          <p class="text-muted text-sm">{{ $t('wsSettings.needAdminExport') }}</p>
        </div>
      </div>
      <PortableBackupPanel v-else :ws-id="wsId" :can-restore="myRole === 'owner'" />
    </template>

    <template v-else-if="activeTab === 'migration' && isAdmin">
      <div v-if="migrationStatus && !migrationStatus.enabled" class="card">
        <div class="card-body">
          <div class="app-banner app-banner--info">
            <span class="mdi mdi-information-outline app-banner-icon"></span>
            <div class="app-banner-content">
              <p class="app-banner-title">{{ $t('wsMigration.disabledTitle') }}</p>
              <p class="app-banner-text">{{ $t('wsMigration.disabledHint') }}</p>
            </div>
          </div>
        </div>
      </div>
      <template v-else-if="migrationStatus">
        <MigrationOutboundPanel v-if="isOwner" :key="wsId" :ws-id="wsId" />
        <div v-else class="card">
          <div class="card-header"><h2>{{ $t('wsMigration.moveTitle') }}</h2></div>
          <div class="card-body">
            <p class="text-muted text-sm">{{ $t('wsMigration.ownerOnly') }}</p>
          </div>
        </div>
        <div class="card" style="margin-top: 16px">
          <div class="card-header"><h2>{{ $t('wsMigration.bringTitle') }}</h2></div>
          <div class="card-body">
            <p class="text-muted text-sm" style="margin-top: 0">{{ $t('wsMigration.bringHint') }}</p>
            <RouterLink v-if="auth.canCreateWorkspace" to="/workspaces/import" class="btn btn-secondary">
              <span class="mdi mdi-import"></span>{{ $t('switcher.import') }}</RouterLink>
            <p v-else class="text-muted text-sm">{{ $t('wsMigration.cannotCreate') }}</p>
          </div>
        </div>
      </template>
    </template>

    <WorkspaceKeysPanel v-else-if="activeTab === 'encryption' && isAdmin" :ws-id="wsId" :ws-name="form.displayName" />

    <!-- Notifications (Telegram channels) -->
    <NotificationChannels v-else-if="activeTab === 'notifications'" />

  <!-- Delete workspace: type-to-confirm, then live teardown progress -->
  <Teleport to="body">
    <!-- Confirm step -->
    <AppModal v-if="deleteModalOpen && (!deletionJob)" @close="closeDeleteModal">
      <div class="modal-header">
        <h3>{{ $t('wsSettings.deleteWorkspace') }}</h3>
        <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="closeDeleteModal"><span class="mdi mdi-close"></span></button>
      </div>
      <div class="modal-body">
        <div class="danger-note">
          <span class="mdi mdi-alert-outline"></span>
          <i18n-t keypath="wsSettings.deleteWarning" tag="div">
            <template #name><strong>{{ form.name }}</strong></template>
            <template #resources><strong>{{ $t('wsSettings.allItsResources') }}</strong></template>
          </i18n-t>
        </div>
        <div class="form-group" style="margin-top: 16px">
          <i18n-t keypath="wsSettings.typeToConfirm" tag="label" class="form-label"><template #name><strong>{{ form.name }}</strong></template></i18n-t>
          <input
            v-model="confirmName"
            class="form-input"
            :placeholder="form.name"
            autocomplete="off"
            autocapitalize="off"
            spellcheck="false"
            :aria-label="$t('wsSettings.confirmNameLabel')"
            @keyup.enter="confirmDelete"
          />
        </div>
      </div>
      <div class="modal-footer">
        <button type="button" class="btn btn-secondary" @click="closeDeleteModal">{{ $t('action.cancel') }}</button>
        <button type="button" class="btn btn-danger" :disabled="!deleteArmed" @click="confirmDelete">{{ $t('wsSettings.deleteWorkspace') }}</button>
      </div>
    </AppModal>
    <!-- Progress step -->
    <AppModal v-else-if="deleteModalOpen && deletionJob" @close="closeDeleteModal">
      <div class="modal-header">
        <h3>{{ deletionJob.status === 'failed' ? $t('wsSettings.deletionFailed') : $t('wsSettings.deleting', { name: form.name }) }}</h3>
        <button v-if="deletionJob.status !== 'running'" class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" @click="closeDeleteModal">
          <span class="mdi mdi-close"></span>
        </button>
      </div>
      <div class="modal-body">
        <ul class="delete-steps">
          <li v-for="p in deletionJob.phases" :key="p.key" class="delete-step" :class="`is-${p.status}`">
            <span class="mdi step-icon" :class="stepIcon(p.status)"></span>
            <span class="step-label">{{ p.label }}</span>
          </li>
        </ul>
        <p v-if="deletionJob.status === 'running' && deletionJob.message" class="delete-msg">
          {{ deletionJob.message }}
        </p>
        <div v-else-if="deletionJob.status === 'failed'" class="danger-note" style="margin-top: 14px">
          <span class="mdi mdi-alert-outline"></span>
          <div>{{ deletionJob.error || $t('wsSettings.notFullyDeleted') }}</div>
        </div>
      </div>
      <div v-if="deletionJob.status === 'failed'" class="modal-footer">
        <button type="button" class="btn btn-secondary" @click="closeDeleteModal">{{ $t('shell.close') }}</button>
      </div>
    </AppModal>
  </Teleport>

  <ConfirmDialog
    :open="!!pendingRemoveMember"
    :title="$t('confirm.title.removeMember')"
    :message="$t('confirm.message.workspaceSettings.removeNameFromThis', { name: pendingRemoveMember?.name })"
    :confirm-label="$t('action.remove')"
    variant="danger"
    :busy="removingMember"
    @confirm="confirmRemoveMember"
    @cancel="pendingRemoveMember = null"
  />
  <ConfirmDialog
    :open="!!pendingRevokeInvite"
    :title="$t('confirm.title.revokeInvitation')"
    :message="$t('confirm.message.workspaceSettings.revokeInvitation', { email: pendingRevokeInvite?.email })"
    :confirm-label="$t('action.revoke')"
    variant="danger"
    :busy="revokingInvite"
    @confirm="confirmRevokeInvite"
    @cancel="pendingRevokeInvite = null"
  />
  </div>
</template>

<style scoped>
.sa-badge { margin-left: 6px; vertical-align: middle; font-size: 11px; }
.sa-badge .mdi { font-size: 12px; margin-right: 2px; }
.ws-title {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-top: 8px;
}
.ws-title h1 {
  margin: 0;
  display: flex;
  align-items: center;
  gap: 8px;
}
.ws-title-handle {
  font-size: 12px;
  color: var(--text-muted);
}
.ws-title-avatar {
  width: 40px;
  height: 40px;
  border-radius: var(--radius);
  background: var(--primary-600);
  color: #fff;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 18px;
  font-weight: 700;
  flex-shrink: 0;
}
/* Off the brand accent on purpose: system is the platform's own, privileged relaxes the security profile. */
.ws-title-avatar-system {
  background: var(--danger-600, #dc2626);
}
.ws-title-avatar-privileged {
  background: var(--warning-600, #d97706);
}
.dedicated-note {
  display: flex; align-items: center; gap: 8px; margin-bottom: 16px;
  padding: 10px 14px; border: 1px solid var(--border); border-radius: 8px;
  font-size: 13px; color: var(--text-muted);
}
.dedicated-note .mdi { color: var(--success, #22c55e); font-size: 16px; }

.invite-form {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
}
.invite-form .form-input {
  max-width: 280px;
}
.invite-form .form-select {
  max-width: 150px;
}
.tab .mdi {
  font-size: 15px;
  margin-right: 4px;
}
.backup-fields {
  border: 0;
  padding: 0;
  margin: 16px 0 0;
  min-width: 0;
}
.backup-fields:disabled {
  opacity: 0.55;
}
.form-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: 12px 16px;
  margin-bottom: 8px;
}
.toggle-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-top: 8px;
}
.toggle-row {
  display: flex;
  align-items: center;
  gap: 8px;
  cursor: pointer;
  color: var(--text-primary);
}
.toggle-row input {
  width: auto;
  margin: 0;
}
.backup-actions {
  display: flex;
  gap: 10px;
  margin-top: 20px;
}
.test-result {
  margin-top: 16px;
  padding: 12px 14px;
  border-radius: 8px;
  border: 1px solid var(--border-primary);
  background: var(--bg-tertiary);
  font-size: 13px;
}
.test-result.test-failed {
  border-color: var(--danger-500, var(--danger-600));
}
.test-headline {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin: 0;
}
.test-ok .test-headline .mdi {
  color: var(--success-500, var(--primary-500));
}
.test-failed .test-headline .mdi {
  color: var(--danger-500, var(--danger-600));
}
.test-checks {
  margin: 10px 0 0;
  padding-left: 4px;
  list-style: none;
}
.test-checks li {
  display: flex;
  align-items: baseline;
  gap: 6px;
  margin-bottom: 4px;
}
.test-checks code {
  font-size: 12px;
}
.meter { margin-bottom: 16px; }
.meter-head { display: flex; justify-content: space-between; font-size: 13px; color: var(--text-secondary); margin-bottom: 6px; }
.meter-count { font-variant-numeric: tabular-nums; color: var(--text-muted); }
.meter-track { height: 8px; border-radius: 4px; background: var(--bg-tertiary); overflow: hidden; }
.meter-fill { height: 100%; border-radius: 4px; background: var(--primary-500); transition: width 200ms ease; }
.meter-fill.meter-warn { background: var(--warning-500); }
.meter-fill.meter-full { background: var(--danger-500, var(--danger-600)); }
.meter-flat .meter-head { margin-bottom: 0; }
.caps { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; margin-top: 20px; padding-top: 16px; border-top: 1px solid var(--border-primary); }
.live-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 12px; }
.live-stat { display: flex; flex-direction: column; gap: 2px; padding: 14px 16px; border-radius: var(--radius); background: var(--bg-tertiary); }
.live-value { font-size: 22px; font-weight: 600; font-variant-numeric: tabular-nums; line-height: 1.2; }
.live-label { font-size: 12px; color: var(--text-muted); }
.live-sub { font-size: 11px; color: var(--text-muted); opacity: 0.8; }
.live-spark { margin-top: 8px; width: 100%; }
.text-muted { color: var(--text-muted); }
.text-sm { font-size: 13px; }
.mono { font-family: monospace; }
.ws-id { display: inline-block; padding: 4px 10px; border-radius: var(--radius); background: var(--bg-tertiary); color: var(--text-secondary); font-size: 13px; }
.slug-row { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }

/* --- Delete workspace: warning note + live teardown stepper --- */
.danger-note {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 12px 14px;
  border-radius: var(--radius);
  background: var(--danger-50, rgba(220, 38, 38, 0.06));
  border: 1px solid var(--danger-200, rgba(220, 38, 38, 0.25));
  color: var(--text-primary);
  font-size: 13px;
  line-height: 1.45;
}
.danger-note .mdi {
  font-size: 18px;
  flex-shrink: 0;
  color: var(--danger-600);
}
.delete-steps {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.delete-step {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 10px;
  border-radius: var(--radius);
  font-size: 14px;
  color: var(--text-muted);
  transition: background 0.15s, color 0.15s;
}
.delete-step .step-icon {
  font-size: 18px;
  flex-shrink: 0;
  color: var(--text-muted);
}
.delete-step.is-active {
  background: var(--primary-50);
  color: var(--text-primary);
  font-weight: 600;
}
.delete-step.is-active .step-icon {
  color: var(--primary-600);
}
.delete-step.is-done {
  color: var(--text-primary);
}
.delete-step.is-done .step-icon {
  color: var(--success-500, #16a34a);
}
.delete-step.is-error .step-icon {
  color: var(--danger-500, var(--danger-600));
}
.delete-msg {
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
.remove-encryption {
  margin-top: 8px;
}
.encryption-removed {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 8px 10px;
  border-radius: 6px;
  border: 1px solid var(--warning-200);
  background: var(--warning-50);
  color: var(--warning-700);
  font-size: 13px;
}
</style>
