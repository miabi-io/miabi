<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { adminApi, type SCIMToken } from '@/api/admin'
import { clustersApi } from '@/api/clusters'
import type { Cluster, OrganizationDetail, OrganizationUpdate, WorkspaceCreationMode } from '@/api/types'
import { useNotificationStore } from '@/stores/notification'
import { useEntitlement } from '@/composables/useEntitlement'
import { copyText } from '@/utils/clipboard'
import { fmtDateTime } from '@/utils/datetime'
import ConfirmDialog from '@/components/ConfirmDialog.vue'

const route = useRoute()
const router = useRouter()
const notify = useNotificationStore()
const entitlement = useEntitlement('organizations')
const ownerLimit = useEntitlement('user_workspace_limit')
const scim = useEntitlement('scim')
const ownerCapMutable = computed(() => entitlement.mutable.value && ownerLimit.mutable.value)

const orgId = computed(() => Number(route.params.id))
const org = ref<OrganizationDetail | null>(null)
const clusters = ref<Cluster[]>([])
const loading = ref(false)
const saving = ref(false)
const confirmDelete = ref(false)
const confirmPromote = ref(false)

type LimitMode = 'inherit' | 'unlimited' | 'custom'

const form = ref({
  display_name: '',
  max_workspaces: 0,
  unlimited: true,
  default_cluster_id: 0,
  // Tri-state because an empty number field would read as 0, which means none.
  per_user_mode: 'inherit' as LimitMode,
  per_user: 10,
  joined_mode: 'inherit' as LimitMode,
  joined: 10,
  // 'inherit' here means the owner gets the per-user cap like everyone else.
  owner_mode: 'inherit' as LimitMode,
  owner: 10,
  creation: 'inherit' as 'inherit' | WorkspaceCreationMode,
})

const CREATION_LABELS: Record<WorkspaceCreationMode, string> = {
  anyone: 'Anyone',
  except_invited: 'Anyone except users who joined from an invitation',
  admins_only: 'Administrators and the organization owner only',
  console: 'Miabi Console only',
}
// Console mode is platform-wide (MIABI_WORKSPACE_CREATION), never an organization's choice.
const ORG_CREATION_MODES = (Object.keys(CREATION_LABELS) as WorkspaceCreationMode[]).filter((m) => m !== 'console')

// The platform defaults, shown in the Inherit labels so an admin can see what they are inheriting.
const platformDefaults = ref({ owned: null as number | null, joined: null as number | null, creation: '' })
function defaultLabel(n: number | null): string {
  if (n === null) return 'the platform default'
  return n < 0 ? 'unlimited' : String(n)
}

function modeOf(v: number | null | undefined): LimitMode {
  if (v === null || v === undefined) return 'inherit'
  return v < 0 ? 'unlimited' : 'custom'
}
function limitValue(mode: LimitMode, n: number): number | undefined {
  if (mode === 'inherit') return undefined
  return mode === 'unlimited' ? -1 : Math.max(0, Number(n) || 0)
}

async function load() {
  loading.value = true
  try {
    const [detail, clusterList, settingList] = await Promise.all([
      adminApi.getOrganization(orgId.value),
      clustersApi.list().catch(() => ({ data: { data: [] as Cluster[] } })),
      adminApi.listSettings().catch(() => ({ data: { data: [] as { key: string; value: string }[] } })),
    ])
    org.value = detail.data.data
    clusters.value = clusterList.data.data ?? []
    const setting = (key: string): number | null => {
      const row = (settingList.data.data ?? []).find((r) => r.key === key)
      const n = row ? Number(row.value) : NaN
      return Number.isFinite(n) ? n : null
    }
    platformDefaults.value = {
      owned: setting('max_workspaces_per_user'),
      joined: setting('max_workspace_memberships_per_user'),
      creation: (settingList.data.data ?? []).find((r) => r.key === 'workspace_creation')?.value ?? '',
    }
    form.value = {
      display_name: org.value.display_name,
      max_workspaces: org.value.max_workspaces < 0 ? 0 : org.value.max_workspaces,
      unlimited: org.value.max_workspaces < 0,
      default_cluster_id: org.value.default_cluster_id ?? 0,
      per_user_mode: modeOf(org.value.max_workspaces_per_user),
      per_user: Math.max(0, org.value.max_workspaces_per_user ?? platformDefaults.value.owned ?? 10),
      joined_mode: modeOf(org.value.max_workspace_memberships_per_user),
      joined: Math.max(0, org.value.max_workspace_memberships_per_user ?? 10),
      owner_mode: modeOf(org.value.max_workspaces_per_owner),
      owner: Math.max(0, org.value.max_workspaces_per_owner ?? 10),
      creation: org.value.workspace_creation ?? 'inherit',
    }
  } catch (e) {
    notify.apiError(e)
    router.replace('/admin/organizations')
  } finally {
    loading.value = false
  }
}
watch(orgId, load, { immediate: true })

const scimTokens = ref<SCIMToken[]>([])
const scimName = ref('')
const scimCreating = ref(false)
const scimRevealed = ref<string | null>(null)
const scimPendingRevoke = ref<SCIMToken | null>(null)
const scimBaseUrl = `${window.location.origin}/scim/v2`
const orgScimTokens = computed(() => scimTokens.value.filter((t) => t.organization_id === orgId.value))
const unboundScimTokens = computed(() => scimTokens.value.filter((t) => !t.organization_id).length)

async function loadScimTokens() {
  if (!scim.has.value) return
  try {
    scimTokens.value = (await adminApi.listSCIMTokens()).data.data ?? []
  } catch (e) {
    notify.apiError(e)
  }
}
watch([orgId, scim.has], () => {
  scimRevealed.value = null
  loadScimTokens()
}, { immediate: true })

async function createScimToken() {
  const name = scimName.value.trim()
  if (!name) return
  scimCreating.value = true
  try {
    scimRevealed.value = (await adminApi.createSCIMToken(name, orgId.value)).data.data.token
    scimName.value = ''
    await loadScimTokens()
  } catch (e) {
    notify.apiError(e)
  } finally {
    scimCreating.value = false
  }
}

async function revokeScimToken() {
  const tok = scimPendingRevoke.value
  scimPendingRevoke.value = null
  if (!tok) return
  try {
    await adminApi.deleteSCIMToken(tok.id)
    notify.success('SCIM token revoked')
    await loadScimTokens()
  } catch (e) {
    notify.apiError(e)
  }
}

async function copyScim(text: string) {
  if (await copyText(text)) notify.success('Copied')
}

// The organization runs its own locations, so its workspaces deploy only there.
const confined = computed(() => (org.value?.clusters.length ?? 0) > 0)
const selectableClusters = computed(() =>
  confined.value ? clusters.value.filter((c) => c.organization_id === orgId.value) : clusters.value.filter((c) => !c.organization_id),
)
const clusterLabel = (c: { name: string; display_name?: string }) => c.display_name || c.name

const usage = computed(() => {
  const o = org.value
  if (!o) return ''
  return o.max_workspaces < 0 ? `${o.workspaces.length} workspaces` : `${o.workspaces.length} of ${o.max_workspaces}`
})
const atCap = computed(() => !!org.value && org.value.max_workspaces >= 0 && org.value.workspaces.length >= org.value.max_workspaces)

const dirty = computed(() => {
  const o = org.value
  if (!o) return false
  const cap = form.value.unlimited ? -1 : Math.max(0, Number(form.value.max_workspaces) || 0)
  const perUser = limitValue(form.value.per_user_mode, form.value.per_user)
  const joined = limitValue(form.value.joined_mode, form.value.joined)
  return (
    form.value.display_name.trim() !== o.display_name ||
    cap !== o.max_workspaces ||
    form.value.default_cluster_id !== (o.default_cluster_id ?? 0) ||
    perUser !== (o.max_workspaces_per_user ?? undefined) ||
    joined !== (o.max_workspace_memberships_per_user ?? undefined) ||
    limitValue(form.value.owner_mode, form.value.owner) !== (o.max_workspaces_per_owner ?? undefined) ||
    form.value.creation !== (o.workspace_creation ?? 'inherit')
  )
})

// The default org's label stays editable in Community; a label-only change must send no gated field.
const labelOnlyChange = computed(() => {
  const o = org.value
  if (!o) return false
  const cap = form.value.unlimited ? -1 : Math.max(0, Number(form.value.max_workspaces) || 0)
  return (
    form.value.display_name.trim() !== o.display_name &&
    cap === o.max_workspaces &&
    limitValue(form.value.per_user_mode, form.value.per_user) === (o.max_workspaces_per_user ?? undefined) &&
    limitValue(form.value.joined_mode, form.value.joined) === (o.max_workspace_memberships_per_user ?? undefined) &&
    limitValue(form.value.owner_mode, form.value.owner) === (o.max_workspaces_per_owner ?? undefined) &&
    form.value.creation === (o.workspace_creation ?? 'inherit') &&
    form.value.default_cluster_id === (o.default_cluster_id ?? 0)
  )
})

async function save() {
  saving.value = true
  try {
    const o = org.value
    const payload: OrganizationUpdate = { display_name: form.value.display_name.trim() }
    const cap = form.value.unlimited ? -1 : Math.max(0, Number(form.value.max_workspaces) || 0)
    // Limits are entitlement-gated, so resending an unchanged one would refuse an allowed Community edit.
    if (o && cap !== o.max_workspaces) payload.max_workspaces = cap
    const perUser = limitValue(form.value.per_user_mode, form.value.per_user)
    if (o && perUser !== (o.max_workspaces_per_user ?? undefined)) {
      if (form.value.per_user_mode === 'inherit') payload.inherit_workspaces_per_user = true
      else payload.max_workspaces_per_user = perUser
    }
    const joined = limitValue(form.value.joined_mode, form.value.joined)
    if (o && joined !== (o.max_workspace_memberships_per_user ?? undefined)) {
      if (form.value.joined_mode === 'inherit') payload.inherit_workspace_memberships_per_user = true
      else payload.max_workspace_memberships_per_user = joined
    }
    const owner = limitValue(form.value.owner_mode, form.value.owner)
    if (o && owner !== (o.max_workspaces_per_owner ?? undefined)) {
      if (form.value.owner_mode === 'inherit') payload.owner_same_as_users = true
      else payload.max_workspaces_per_owner = owner
    }
    if (o && form.value.creation !== (o.workspace_creation ?? 'inherit')) {
      payload.workspace_creation = form.value.creation
    }
    // The location is entitlement-gated, so sending it unchanged would refuse an otherwise allowed edit.
    if (o && form.value.default_cluster_id !== (o.default_cluster_id ?? 0)) {
      payload.default_cluster_id = form.value.default_cluster_id
    }
    await adminApi.updateOrganization(orgId.value, payload)
    notify.success('Organization updated')
    await load()
  } catch (e) {
    notify.apiError(e)
  } finally {
    saving.value = false
  }
}

async function promote() {
  confirmPromote.value = false
  try {
    await adminApi.setDefaultOrganization(orgId.value)
    notify.success('Default organization updated')
    await load()
  } catch (e) {
    notify.apiError(e)
  }
}

async function remove() {
  confirmDelete.value = false
  try {
    await adminApi.deleteOrganization(orgId.value)
    notify.success('Organization deleted')
    router.replace('/admin/organizations')
  } catch (e) {
    notify.apiError(e)
  }
}

const promoteMessage = computed(() => {
  const base = `New users and workspaces that name no organization will belong to "${org.value?.display_name ?? ''}". Existing ones do not move.`
  if (!confined.value) return base
  const where = (org.value?.clusters ?? []).map(clusterLabel).join(', ')
  return `${base} It runs its own locations (${where}), so those new workspaces will deploy there and nowhere else.`
})
</script>

<template>
  <div>
    <div class="page-header">
      <div>
        <button class="btn btn-ghost btn-sm" @click="router.push('/admin/organizations')">
          <span class="mdi mdi-arrow-left"></span> Organizations
        </button>
        <h1 style="margin-top: 6px">
          {{ org?.display_name || org?.name || '…' }}
          <span v-if="org?.is_default" class="badge badge-info">default</span>
          <span v-if="confined" class="badge badge-muted"><span class="mdi mdi-server-security"></span> dedicated</span>
        </h1>
        <p class="cell-sub mono">{{ org?.name }}</p>
      </div>
      <div v-if="org" style="display: flex; gap: 8px">
        <button v-if="!org.is_default" class="btn btn-secondary" :disabled="!entitlement.mutable.value" @click="confirmPromote = true">
          Make default
        </button>
        <button
          class="btn btn-danger"
          :disabled="org.is_default || !entitlement.mutable.value"
          :title="org.is_default ? 'The default organization cannot be deleted' : ''"
          @click="confirmDelete = true"
        >
          Delete
        </button>
      </div>
    </div>

    <div v-if="loading && !org" class="card"><div class="card-body"><span class="spinner"></span></div></div>

    <template v-else-if="org">
      <div class="card">
        <div class="card-header"><h2>Overview</h2></div>
        <div class="card-body">
          <div class="form-group">
            <label class="form-label">Workspaces</label>
            <div>
              {{ usage }}
              <span v-if="atCap" class="badge badge-warning">at limit</span>
              <span v-else-if="org.max_workspaces === 0" class="cell-sub">no workspaces allowed</span>
            </div>
          </div>
          <div class="form-group">
            <label class="form-label">Users</label>
            <div>{{ org.user_count }}</div>
          </div>
          <div class="form-group">
            <label class="form-label">Owner</label>
            <div v-if="org.owner_name">{{ org.owner_name }} <span class="cell-sub">{{ org.owner_email }}</span></div>
            <div v-else class="text-muted">Not assigned</div>
          </div>
          <div class="form-group" style="margin-bottom: 0">
            <label class="form-label">Identifier</label>
            <code class="mono">{{ org.uid }}</code>
          </div>
        </div>
      </div>

      <div class="card mt-4">
        <div class="card-header"><h2>Settings</h2></div>
        <div class="card-body">
          <div class="form-group">
            <label class="form-label">Display name</label>
            <input v-model="form.display_name" class="form-input" style="max-width: 420px" />
          </div>
          <div v-if="!entitlement.has.value" class="form-hint" style="margin-bottom: 16px">
            <span class="mdi mdi-lock-outline"></span>
            Workspace limits come from
            <router-link to="/admin/settings">Platform Settings</router-link> in this edition. With an
            Enterprise licence this organization's own limits take over.
          </div>
          <div class="form-group">
            <label class="form-label">
              Workspace limit
              <span v-if="!entitlement.has.value" class="badge badge-neutral" style="margin-left: 6px" title="Organization limits require an Enterprise license">
                <span class="mdi mdi-lock-outline"></span> Enterprise
              </span>
            </label>
            <label class="checkbox-row">
              <input v-model="form.unlimited" type="checkbox" :disabled="!entitlement.mutable.value" />
              <span>Unlimited</span>
            </label>
            <input
              v-if="!form.unlimited"
              v-model.number="form.max_workspaces"
              type="number"
              min="0"
              class="form-input"
              :disabled="!entitlement.mutable.value"
              style="max-width: 200px; margin-top: 8px"
            />
            <p class="form-hint">
              How many workspaces this organization may hold in total. Workspaces already created stay;
              only the next one is refused. A limit of 0 allows none at all.
            </p>
          </div>
          <div class="form-group">
            <label class="form-label">Who can create workspaces</label>
            <select v-model="form.creation" class="form-select" :disabled="!entitlement.mutable.value" style="max-width: 420px">
              <option value="inherit">
                Inherit the platform setting{{ platformDefaults.creation ? ` (${CREATION_LABELS[platformDefaults.creation as WorkspaceCreationMode] ?? platformDefaults.creation})` : '' }}
              </option>
              <option v-for="mode in ORG_CREATION_MODES" :key="mode" :value="mode">{{ CREATION_LABELS[mode] }}</option>
            </select>
            <p class="form-hint">
              Applies to this organization's users. Platform admins can always create workspaces, and an
              administrator can allow or deny a single user from their page. Existing workspaces are not
              affected.
            </p>
          </div>
          <div class="form-group">
            <label class="form-label">Workspaces per user — owned</label>
            <select v-model="form.per_user_mode" class="form-select" :disabled="!entitlement.mutable.value" style="max-width: 420px">
              <option value="inherit">Inherit the platform default ({{ defaultLabel(platformDefaults.owned) }})</option>
              <option value="unlimited">Unlimited</option>
              <option value="custom">Limit to…</option>
            </select>
            <input
              v-if="form.per_user_mode === 'custom'"
              v-model.number="form.per_user"
              type="number"
              min="0"
              class="form-input"
              :disabled="!entitlement.mutable.value"
              style="max-width: 200px; margin-top: 8px"
            />
            <p class="form-hint">
              How many workspaces one of this organization's users may own. With a licence this is where
              it is set; <router-link to="/admin/settings">Platform Settings</router-link> supplies the
              default for organizations that inherit, and governs outright without one.
            </p>
          </div>
          <div class="form-group">
            <label class="form-label">
              Workspaces owned by the organization owner
              <span v-if="!ownerLimit.has.value" class="badge badge-neutral" style="margin-left: 6px" title="A separate owner limit requires an Enterprise license">
                <span class="mdi mdi-lock-outline"></span> Enterprise
              </span>
            </label>
            <select v-model="form.owner_mode" class="form-select" :disabled="!ownerCapMutable" style="max-width: 420px">
              <option value="inherit">Same as other users</option>
              <option value="unlimited">Unlimited</option>
              <option value="custom">Limit to…</option>
            </select>
            <input
              v-if="form.owner_mode === 'custom'"
              v-model.number="form.owner"
              type="number"
              min="0"
              class="form-input"
              :disabled="!ownerCapMutable"
              style="max-width: 200px; margin-top: 8px"
            />
            <p class="form-hint">
              Replaces the per-user limit above for
              <template v-if="org.owner_name"><strong>{{ org.owner_name }}</strong></template>
              <template v-else>the owner (none is assigned yet)</template>,
              and moves with ownership. The organization's workspace limit still applies, and a limit set
              on the owner's own user page takes precedence.
            </p>
          </div>
          <div class="form-group">
            <label class="form-label">Workspaces per user — joined as member</label>
            <select v-model="form.joined_mode" class="form-select" :disabled="!entitlement.mutable.value" style="max-width: 420px">
              <option value="inherit">Inherit the platform default ({{ defaultLabel(platformDefaults.joined) }})</option>
              <option value="unlimited">Unlimited</option>
              <option value="custom">Limit to…</option>
            </select>
            <input
              v-if="form.joined_mode === 'custom'"
              v-model.number="form.joined"
              type="number"
              min="0"
              class="form-input"
              :disabled="!entitlement.mutable.value"
              style="max-width: 200px; margin-top: 8px"
            />
            <p class="form-hint">
              How many other workspaces one of its users may be a member of. Workspaces they own are
              counted by the limit above, not this one.
            </p>
          </div>
          <div class="form-group">
            <label class="form-label">
              Default location
              <span v-if="!entitlement.has.value" class="badge badge-neutral" style="margin-left: 6px" title="Choosing where an organization's workspaces land requires an Enterprise license">
                <span class="mdi mdi-lock-outline"></span> Enterprise
              </span>
            </label>
            <select v-model.number="form.default_cluster_id" class="form-select" :disabled="!entitlement.mutable.value" style="max-width: 420px">
              <option :value="0">{{ confined ? 'First dedicated location' : 'Platform default' }}</option>
              <option v-for="c in selectableClusters" :key="c.id" :value="c.id">{{ clusterLabel(c) }}</option>
            </select>
            <p class="form-hint">
              Where this organization's new workspaces put their resources when they name no location.
              <template v-if="confined">
                Only its own locations are offered — a shared one would be refused.
              </template>
            </p>
          </div>
          <div style="display: flex; justify-content: flex-end">
            <button class="btn btn-primary" :disabled="saving || !dirty || (!entitlement.mutable.value && !labelOnlyChange)" @click="save">
              {{ saving ? 'Saving…' : 'Save changes' }}
            </button>
          </div>
        </div>
      </div>

      <div class="card mt-4">
        <div class="card-header">
          <h2>Dedicated locations</h2>
        </div>
        <div v-if="!org.clusters.length" class="card-body">
          <p class="text-muted" style="margin: 0">
            None. This organization's workspaces deploy to the shared locations, alongside every other tenant.
            Dedicate one from the location's own page.
          </p>
        </div>
        <div v-else class="table-wrapper">
          <table>
            <thead><tr><th>Location</th><th>Handle</th><th></th></tr></thead>
            <tbody>
              <tr v-for="c in org.clusters" :key="c.id">
                <td>
                  {{ clusterLabel(c) }}
                  <span v-if="c.cordoned" class="badge badge-warning">cordoned</span>
                </td>
                <td class="mono">{{ c.name }}</td>
                <td style="text-align: right">
                  <button class="btn btn-ghost btn-sm" @click="router.push(`/admin/clusters/${c.id}`)">Open</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-if="org.clusters.length" class="card-body" style="padding-top: 0">
          <p class="text-muted text-sm" style="margin: 0">
            This organization deploys only here — its workspaces cannot use a shared location, and no other tenant
            can use these.
          </p>
        </div>
      </div>

      <div class="card mt-4">
        <div class="card-header">
          <h2>
            SCIM provisioning
            <span v-if="!scim.has.value" class="badge badge-neutral" style="margin-left: 6px" title="SCIM provisioning requires an Enterprise license">
              <span class="mdi mdi-lock-outline"></span> Enterprise
            </span>
          </h2>
        </div>
        <div class="card-body">
          <p class="text-muted" style="margin-top: 0">
            A token made here provisions only this organization's identity-provider accounts: users it creates join
            this organization, and it cannot read, change or deactivate anyone else.
          </p>
          <template v-if="scim.has.value">
            <div v-if="scimRevealed" class="app-banner app-banner--info mb-4">
              <span class="mdi mdi-key-outline app-banner-icon"></span>
              <div class="app-banner-content">
                <p class="app-banner-title">SCIM token</p>
                <p class="app-banner-text">Copy it now: it is shown only once. Give your identity provider this token and the base URL {{ scimBaseUrl }}.</p>
                <div class="code-block" style="margin-top: 8px">{{ scimRevealed }}</div>
              </div>
              <div class="app-banner-actions">
                <button class="app-banner-btn" @click="copyScim(scimRevealed)">Copy token</button>
                <button class="app-banner-btn" @click="copyScim(scimBaseUrl)">Copy URL</button>
              </div>
            </div>
            <form style="display: flex; gap: 8px" @submit.prevent="createScimToken">
              <input v-model="scimName" class="form-input" placeholder="Token name, e.g. okta" :disabled="!scim.mutable.value" />
              <button class="btn btn-primary" type="submit" :disabled="scimCreating || !scimName.trim() || !scim.mutable.value">
                {{ scimCreating ? 'Creating…' : 'Create token' }}
              </button>
            </form>
            <p v-if="unboundScimTokens" class="text-muted text-sm" style="margin: 8px 0 0">
              {{ unboundScimTokens }} platform-wide token{{ unboundScimTokens === 1 ? '' : 's' }} not bound to an
              organization can still provision every identity-provider account.
            </p>
          </template>
        </div>
        <div v-if="scim.has.value && orgScimTokens.length" class="table-wrapper">
          <table>
            <thead><tr><th>Name</th><th>Last used</th><th>Created</th><th></th></tr></thead>
            <tbody>
              <tr v-for="t in orgScimTokens" :key="t.id">
                <td>{{ t.name }}</td>
                <td class="cell-sub">{{ t.last_used_at ? fmtDateTime(t.last_used_at) : 'Never' }}</td>
                <td class="cell-sub">{{ fmtDateTime(t.created_at) }}</td>
                <td style="text-align: right">
                  <button class="btn btn-ghost btn-sm" :disabled="!scim.mutable.value" @click="scimPendingRevoke = t">Revoke</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div class="card mt-4">
        <div class="card-header"><h2>Workspaces</h2></div>
        <div v-if="!org.workspaces.length" class="card-body">
          <p class="text-muted" style="margin: 0">None yet. A workspace joins this organization when its creator belongs to it.</p>
        </div>
        <div v-else class="table-wrapper">
          <table>
            <thead><tr><th>Workspace</th><th>Handle</th><th></th></tr></thead>
            <tbody>
              <tr v-for="w in org.workspaces" :key="w.id">
                <td>{{ w.display_name || w.name }}</td>
                <td class="mono">{{ w.name }}</td>
                <td style="text-align: right">
                  <button class="btn btn-ghost btn-sm" @click="router.push(`/admin/workspaces/${w.id}`)">Open</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </template>

    <ConfirmDialog
      :open="confirmPromote"
      :title="$t('confirm.title.changeTheDefaultOrganization')"
      :message="promoteMessage"
      :confirm-label="$t('action.makeDefault')"
      @confirm="promote"
      @cancel="confirmPromote = false"
    />

    <ConfirmDialog
      :open="!!scimPendingRevoke"
      title="Revoke SCIM token"
      :message="`The identity provider using &quot;${scimPendingRevoke?.name ?? ''}&quot; will stop provisioning this organization's users. Accounts it already created stay.`"
      confirm-label="Revoke"
      variant="danger"
      @confirm="revokeScimToken"
      @cancel="scimPendingRevoke = null"
    />

    <ConfirmDialog
      :open="confirmDelete"
      :title="$t('confirm.title.deleteOrganization')"
      :message="$t('confirm.message.organizationDetail.displayNameWillBe', { display_name: org?.display_name ?? '' })"
      :confirm-label="$t('action.delete')"
      variant="danger"
      @confirm="remove"
      @cancel="confirmDelete = false"
    />
  </div>
</template>
