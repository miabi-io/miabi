// Shared API types.

import type { LanguageCode } from '@/i18n/languages'

export interface ApiResponse<T> {
  success: boolean
  data: T
  error?: { status_code?: number; code: string; message: string; error?: string }
}

export type ComponentStability = 'preview' | 'beta' | 'stable'
export type ComponentStatus = 'on' | 'off' | 'enterprise'

// ComponentInfo is one independently versioned part of Miabi, shown on the About page.
export interface ComponentInfo {
  id: string
  name: string
  version: string
  stability: ComponentStability
  format_version?: string
  status: ComponentStatus
  catalog?: { templates: number; synced_at?: string; generated_at?: string }
  changelog_url: string
}

export interface AppInfo {
  name: string
  version: string
  commit_id: string
  /** Absent for a build with no ldflags; render nothing rather than "unknown". */
  build_date?: string
  openapi_docs: boolean
  /** The active window, or the next one once its advance notice has begun. */
  maintenance?: import('./maintenance').MaintenanceNotice | null
}

// Numeric limits: -1 = unlimited, 0 = none.
export interface Plan {
  id: number
  name: string
  /** "console" when Miabi Console owns the plan's limits and capabilities. */
  managed_by?: string
  external_key?: string
  description: string
  is_default: boolean
  is_active: boolean
  /** The built-in Unlimited plan on the system workspace; it skips the plan-catalog cap and is not for tenants. */
  system?: boolean
  max_apps: number
  max_database_instances: number
  max_cron_jobs: number
  max_volumes: number
  max_networks: number
  max_api_keys: number
  max_members: number
  max_databases_per_instance: number
  max_cpu_cores: number
  max_memory_mb: number
  max_database_instance_size_mb: number
  max_storage_mb: number
  max_runners: number
  max_gpus: number
  // The database budget: instance CPU and memory limits summed, apart from the apps'.
  max_database_cpu_cores: number
  max_database_memory_mb: number
  /** null follows the platform per-workspace registry quota; 0 refuses pushes. */
  max_registry_storage_mb: number | null
  allow_custom_tls: boolean
  allow_privileged_host_mounts: boolean
  allow_shell_exec: boolean
  allow_shared_storage: boolean
  allow_dns_providers: boolean
  allow_custom_labels: boolean
  allow_platform_runners: boolean
  allow_gpu: boolean
  // Run an app as a replicated Swarm service; the container runtime is always allowed.
  allow_service_runtime: boolean
  // 0 = no default; require_resource_limits refuses an app that still has none.
  default_cpu_millicores: number
  default_memory_mb: number
  require_resource_limits: boolean
  security_profile: SecurityProfile
  // Lets official marketplace apps keep the image's default user even under the "restricted" profile.
  allow_official_image_user: boolean
  // Binds the plan to locations (cluster ids, the first is the default) and a node pool. Enterprise.
  placement?: PlanPlacement
  // Database sizes the plan offers (ids, the first the default). Enterprise.
  database_sizes?: number[] | null
  // Storage classes, by name, the plan's workspaces may create volumes on; empty offers every one.
  storage_classes?: string[] | null
  // Empty offers the whole pool; a workspace's own runners are never bound by its plan.
  platform_runners?: string[] | null
  // The class a volume naming none gets, before the node's own default.
  default_storage_class?: string | null
  created_at?: string
  updated_at?: string
}

// A named CPU and memory limit a database can be given. Enterprise.
export interface DatabaseSize {
  id: number
  name: string
  display_name?: string
  description?: string
  memory_bytes: number
  nano_cpus: number
  created_at?: string
  updated_at?: string
}

export interface DatabaseSizeInput {
  name: string
  display_name: string
  description: string
  memory_mb: number
  cpu_cores: number
}

// The sizes a workspace may give a database; bound means its plan requires one of them.
export interface DatabaseSizeOffer {
  sizes: DatabaseSize[]
  default_id?: number
  bound: boolean
}

export interface PlanPlacement {
  locations?: number[]
  pool?: string
  node_pinning?: boolean | null
}

// "restricted" forces a non-root platform UID (OpenShift-style); "default" is unchanged.
export type SecurityProfile = 'default' | 'restricted'

export type PlanInput = Omit<Plan, 'id' | 'created_at' | 'updated_at'>

// Per-workspace overrides: each field null = inherit the plan.
export interface WorkspaceQuotaOverride {
  workspace_id?: number
  max_apps: number | null
  max_database_instances: number | null
  max_cron_jobs: number | null
  max_volumes: number | null
  max_networks: number | null
  max_api_keys: number | null
  max_members: number | null
  max_databases_per_instance: number | null
  max_cpu_cores: number | null
  max_memory_mb: number | null
  max_database_instance_size_mb: number | null
  max_storage_mb: number | null
  max_runners: number | null
  max_gpus: number | null
  max_database_cpu_cores: number | null
  max_database_memory_mb: number | null
  max_registry_storage_mb?: number | null
  allow_custom_tls: boolean | null
  allow_privileged_host_mounts: boolean | null
  allow_shell_exec: boolean | null
  allow_shared_storage: boolean | null
  allow_dns_providers: boolean | null
  allow_custom_labels: boolean | null
  allow_platform_runners: boolean | null
  allow_gpu: boolean | null
  allow_service_runtime?: boolean | null
  default_cpu_millicores?: number | null
  default_memory_mb?: number | null
  require_resource_limits?: boolean | null
  security_profile: SecurityProfile | null
  allow_official_image_user: boolean | null
  placement?: PlanPlacement | null
  database_sizes?: number[] | null
  storage_classes?: string[] | null
  default_storage_class?: string | null
  platform_runners?: string[] | null
}

export interface ResourceUsage {
  used: number
  limit: number // -1 = unlimited
  // What summed CPU limits may reach when the server overcommits CPU past the limit.
  allowance?: number
}

// The resolved effective limits (numbers + capability flags; no plan metadata).
export type WorkspaceLimits = Pick<Plan,
  | 'max_apps' | 'max_database_instances' | 'max_cron_jobs' | 'max_volumes' | 'max_networks'
  | 'max_api_keys' | 'max_members' | 'max_databases_per_instance' | 'max_cpu_cores' | 'max_memory_mb'
  | 'max_database_instance_size_mb' | 'max_storage_mb' | 'max_runners' | 'max_gpus' | 'max_database_cpu_cores' | 'max_database_memory_mb'
  | 'allow_custom_tls' | 'allow_privileged_host_mounts'
  | 'allow_shell_exec' | 'allow_shared_storage' | 'allow_dns_providers' | 'allow_custom_labels' | 'allow_platform_runners' | 'allow_gpu' | 'security_profile'
  | 'allow_official_image_user' | 'allow_service_runtime'
  | 'default_cpu_millicores' | 'default_memory_mb' | 'require_resource_limits'> & {
  // Server-wide multiple of the CPU caps that summed CPU limits may reach (1 = none).
  cpu_overcommit: number
}

export interface WorkspaceUsage {
  enforced: boolean
  plan_name: string
  limits: WorkspaceLimits
  apps: ResourceUsage
  // Apps missing a CPU or memory limit: unbounded, and invisible to the CPU and memory totals.
  apps_without_limits?: number
  database_instances: ResourceUsage
  cron_jobs: ResourceUsage
  volumes: ResourceUsage
  networks: ResourceUsage
  api_keys: ResourceUsage
  members: ResourceUsage
  runners: ResourceUsage
  cpu_cores: ResourceUsage
  memory_mb: ResourceUsage
  storage_mb: ResourceUsage
  database_cpu_cores: ResourceUsage
  database_memory_mb: ResourceUsage
  capabilities: {
    custom_tls: boolean
    privileged_host_mounts: boolean
    shell_exec: boolean
    shared_storage: boolean
    dns_providers: boolean
    custom_labels: boolean
    // Platform-level Swarm flag exposed to every workspace member.
    cluster_enabled?: boolean
    // The replicated "service" runtime is offered: the cluster is on and the plan allows it.
    service_runtime?: boolean
    // More than one container replica is allowed, with or without a swarm.
    replicas?: boolean
    // A run-as user must then be a non-root numeric uid, not any account the image defines.
    require_non_root?: boolean
  }
}

// Actual live consumption, distinct from WorkspaceUsage, which reports declared quota vs limits.
export interface WorkspaceLiveSample {
  at: string
  containers: number       // running containers sampled
  cpu_percent: number      // summed; 100% == one core fully used
  cpu_cores: number        // cpu_percent / 100
  memory_bytes: number     // actual resident memory in use
  memory_limit_bytes: number
  net_rx_bytes: number
  net_tx_bytes: number
}

export interface WorkspaceHistoryPoint {
  at: string
  cpu_percent: number
  cpu_cores: number
  memory_bytes: number
}

// The dns-provider-catalog endpoint is authoritative; a string so a new host needs no frontend change.
export type DNSProviderType = string

export type DNSFieldType = 'string' | 'password' | 'textarea' | 'enum'

export interface DNSProviderField {
  key: string
  label: string
  type: DNSFieldType
  required?: boolean
  secret?: boolean
  default?: string
  options?: string[]
  placeholder?: string
  help?: string
}

export interface DNSProviderDescriptor {
  type: string
  label: string
  fields: DNSProviderField[]
  docs_url?: string
  challenge_only?: boolean
}

// Credentials are write-only and never returned.
export interface DNSProvider {
  id: number
  workspace_id: number
  name: string
  display_name?: string
  type: DNSProviderType
  status: 'ok' | 'error'
  last_error?: string
  credentials_public?: Record<string, string>
  // managed_by 'console' marks the provider Miabi Console pushes; it cannot be changed here.
  managed_by?: 'console'
  zones?: string[]
  created_at?: string
  updated_at?: string
}

// DNSProviderCredentials is keyed by the field names the type's descriptor declares.
export type DNSProviderCredentials = Record<string, string>

export interface ConnectDNSProviderInput {
  name: string
  display_name?: string
  type: DNSProviderType
  credentials: DNSProviderCredentials
  test_zone?: string
}

export interface UpdateDNSProviderInput {
  display_name?: string
  credentials?: DNSProviderCredentials
  test_zone?: string
}

export interface Pageable {
  current_page: number
  size: number
  total_pages: number
  total_elements: number
  empty: boolean
}

export interface PageableResponse<T> {
  success: boolean
  data: T[]
  pageable: Pageable
}

export type AuthSource = 'local' | 'oauth' | 'ldap' | 'saml' | 'scim'

export interface User {
  id: number
  name: string
  /** Unique handle (lowercase [a-z0-9-]); the directory-friendly identifier. */
  username?: string
  email: string
  role: string
  two_factor_enabled?: boolean
  // True once the user dismissed or completed the getting-started checklist.
  onboarding_dismissed?: boolean
  /** The system that owns the identity: 'local', or the provider that created it. */
  auth_source?: AuthSource
  // True when an identity provider owns the account, so name and username are read-only.
  profile_managed?: boolean
  recovery_codes_remaining?: number
  // For a workspace-bound API key, auth.workspace_id is the workspace the token manages.
  auth?: AuthContext
  // Resolved server-side, so it always names a workspace the user can open (absent when they belong to none).
  default_workspace_id?: number
  preferences?: UserPreferences
  /** 'service' marks a non-human account that authenticates only with API keys. */
  kind?: UserKind
  /** The workspace that owns a service account; absent for people. */
  service_workspace_id?: number | null
  /** How the account came to exist: 'self', 'invitation', 'admin' or an identity provider. */
  signup_source?: string
  /** Enterprise per-user override of the workspace creation mode; absent inherits it. */
  can_create_workspaces?: boolean | null
  /** Populated on /me only: whether the user may create a workspace. */
  workspace_creation?: WorkspaceCreationPolicy
  /** A platform admin's suspension: reads still work, writes are refused (USER_SUSPENDED). */
  suspended_at?: string | null
  suspended_reason?: string
  suspended_until?: string | null
  created_at?: string
  last_login_at?: string | null
}

export type UserKind = 'user' | 'service'

export type WorkspaceCreationMode = 'anyone' | 'except_invited' | 'admins_only' | 'console'

export interface WorkspaceCreationPolicy {
  allowed: boolean
  mode?: WorkspaceCreationMode
  /** Which rule decided: 'admin', 'user', 'organization' or 'platform'. */
  source: string
  /** In console mode, where workspaces are created. */
  console_url?: string
}

export interface InvitationPreview {
  workspace_name: string
  invited_by_name: string
  role: string
  email: string
  expires_at: string
  account_exists: boolean
  signup_allowed: boolean
  sso_required: boolean
}

export interface RegisterFromInvitationResult {
  workspace_id: number
  workspace_name: string
  message: string
}

export type ThemeMode = 'system' | 'light' | 'dark'

// Not an arbitrary colour: see web/src/theme/accents.json for why.
export type AccentCode = 'default' | 'blue' | 'indigo' | 'slate' | 'orange' | 'lime'

export type AccentPolicy = 'default' | 'enforced'

export interface UserPreferences {
  theme: ThemeMode
  /** The console's primary colour, from the fixed set in theme/accents.json. */
  accent: AccentCode
  /** The operator enforces the brand accent, so `accent` is theirs, not a choice. */
  accent_locked?: boolean
  /** Display only — timestamps are stored and served in UTC. */
  timezone: string
  /** Display language from i18n/languages.ts, or `auto` to follow each browser. */
  locale: LanguageCode | 'auto'
  /** The console section a session opens on within the default workspace. */
  landing_view: string
}

// UserPreferencesInput is a partial update: omitted fields keep their stored value.
export interface UserPreferencesInput {
  theme?: ThemeMode
  accent?: AccentCode
  timezone?: string
  locale?: LanguageCode | 'auto'
  landing_view?: string
}

export interface AuthContext {
  method: 'jwt' | 'api_key'
  api_key_id?: number
  workspace_id?: number
  scopes?: string[]
}

export interface Session {
  id: number
  ip_address: string
  user_agent: string
  current: boolean
  created_at: string
  expires_at: string
}

export interface AuthResponse {
  token?: string
  user?: User
  two_factor_required?: boolean
  // No session is issued; reset_token is exchanged with a new password for a real session.
  must_change_password?: boolean
  reset_token?: string
}

// The token is shown once; two_factor_required mirrors login when the account has 2FA.
export interface LoginTokenResponse {
  token?: string
  sha256?: string
  expires_at?: string
  scopes?: string[]
  server_url?: string
  login_command?: string
  curl_example?: string
  two_factor_required?: boolean
  // Set only for the loopback `miabi login` flow, where the raw token is omitted.
  redirect_to?: string
}

export interface TwoFactorSetup {
  secret: string
  url: string
  qr_code: string
}

export interface RecoveryCodes {
  recovery_codes: string[]
}

export interface BrandLink {
  label: string
  url: string
}

// The sign-in page has no user and so no personal preference to read; empty fields mean Miabi's own.
export interface Brand {
  name?: string
  logo_url?: string
  /** For dark grounds: the console sidebar and the dark sign-in page. */
  logo_dark_url?: string
  /** Set only when a favicon was uploaded. */
  favicon_url?: string
  accent?: AccentCode
  accent_policy?: AccentPolicy
  /** Plain text shown above the sign-in form. */
  signin_notice?: string
  links?: BrandLink[]
}

export interface AuthStatus {
  password_reset_enabled: boolean
  brand?: Brand
  /** Whether self-service sign-up is open AND usable. */
  registration_enabled: boolean
  /** Passkeys are bound to the server's public URL; false when it isn't configured. */
  passkeys_enabled: boolean
}

export interface Passkey {
  id: number
  name: string
  /** Backed up by a password manager or platform, so it follows the user across devices. */
  synced: boolean
  last_used_at?: string
  created_at: string
}

export interface PasskeyBegin {
  token: string
  options: { publicKey: Record<string, any> }
}

export interface RegisterInput {
  name: string
  email: string
  password: string
}

export interface RegisterResult {
  verification_required: boolean
  message: string
}

// --- Platform admin ---

export interface AdminUser {
  id: number
  name: string
  username?: string
  email: string
  role: 'admin' | 'user'
  // 'service' is a workspace-owned service account: API keys only, never a platform admin.
  kind?: 'user' | 'service'
  service_workspace_id?: number | null
  active: boolean
  two_factor_enabled?: boolean
  email_verified_at?: string | null
  email_unproven?: boolean
  last_login_at?: string | null
  scheduled_deletion_at?: string | null
  created_at?: string
  // Enterprise per-user overrides (null = inherit the platform default; -1 = unlimited).
  workspace_limit?: number | null
  workspace_membership_limit?: number | null
  // Overrides the organization's workspace creation mode; null = inherit.
  can_create_workspaces?: boolean | null
  // How the account came to exist: 'self', 'invitation', 'admin' or an identity provider.
  signup_source?: string
  // The realm the user's NEW workspaces are created in; null = the default organization.
  organization_id?: number | null
  /** A platform admin's suspension: reads still work, writes are refused (USER_SUSPENDED). */
  suspended_at?: string | null
  suspended_reason?: string
  suspended_until?: string | null
}

/** Exactly one organization is the default, the realm every unassigned workspace, user and IdP resolves to. */
export interface Organization {
  id: number
  uid: string
  /** Globally unique handle; immutable once created. */
  name: string
  display_name: string
  is_default: boolean
  owner_user_id: number
  /** -1 = unlimited, 0 = none allowed, N = N. */
  max_workspaces: number
  /** Per-user caps for this org's users; null inherits the platform default. -1 = unlimited, 0 = none. */
  max_workspaces_per_user?: number | null
  max_workspace_memberships_per_user?: number | null
  /** Replaces the per-user owned cap for the org's owner; null applies the per-user cap to them too. */
  max_workspaces_per_owner?: number | null
  /** The location this organization's new workspaces land in; null = the platform default. */
  default_cluster_id?: number | null
  /** Who among the org's users may create workspaces; null inherits the platform setting. */
  workspace_creation?: WorkspaceCreationMode | null
  enforce_sso: boolean
  /** Filled on list; how many workspaces the organization holds. */
  workspace_count: number
  created_at?: string
  updated_at?: string
}

/** Everything the organization detail page shows, in one call. */
export interface OrganizationDetail extends Organization {
  clusters: Array<{ id: number; name: string; display_name?: string; cordoned: boolean }>
  workspaces: Array<{ id: number; name: string; display_name?: string; owner_id: number }>
  user_count: number
  owner_name?: string
  owner_email?: string
}

export interface OrganizationInput {
  name?: string
  display_name: string
  owner_user_id?: number
  /** Omitted means unlimited; 0 genuinely means no workspaces allowed. */
  max_workspaces?: number
}

export interface OrganizationUpdate {
  display_name?: string
  owner_user_id?: number
  max_workspaces?: number
  /** Per-user caps: -1 unlimited, 0 none. Use inherit_* to fall back to the platform default. */
  max_workspaces_per_user?: number
  max_workspace_memberships_per_user?: number
  inherit_workspaces_per_user?: boolean
  inherit_workspace_memberships_per_user?: boolean
  /** Owner cap (Enterprise): -1 unlimited. owner_same_as_users clears it back to the per-user cap. */
  max_workspaces_per_owner?: number
  owner_same_as_users?: boolean
  /** 'inherit' falls back to the platform setting; omitting the field leaves it unchanged. */
  workspace_creation?: WorkspaceCreationMode | 'inherit'
  /** 0 clears the default location; omitting the field leaves it unchanged. */
  default_cluster_id?: number
}

export interface WorkspaceMemberSummary {
  user_id: number
  name: string
  email: string
  role: string
}

export interface WorkspaceSummary {
  id: number
  name: string
  privileged: boolean
  apps: number
  databases: number
  stacks: number
  members: WorkspaceMemberSummary[]
}

export interface OwnershipTransfer {
  workspace_id: number
  new_owner_id: number
}

export interface AdminUserDetail extends AdminUser {
  /** The realm the user belongs to, resolved to a label. Read-only: fixed at registration. */
  organization_name?: string
  workspaces_owned: number
  workspaces_member: number
  apps_total: number
  apps_running: number
  apps_failed: number
  databases: number
  stacks: number
  owned_workspaces: WorkspaceSummary[]
  recent_events: AdminEvent[]
  passkeys: number
}

export interface AdminWorkspace {
  id: number
  /** Unique handle. */
  name: string
  /** Free-text label shown in the UI. */
  display_name?: string
  owner_id: number
  owner_name: string
  owner_email: string
  privileged: boolean
  /** The built-in platform workspace, which cannot be renamed or deleted. */
  system: boolean
  plan_id?: number | null
  restriction?: WorkspaceRestriction
  apps_count: number
  databases_count: number
  stacks_count: number
  members_count: number
  created_at: string
}

export interface AdminWorkspaceMember {
  id: number
  workspace_id: number
  user_id: number
  role: WorkspaceRole
  /** The SSO provider whose groups granted this membership; empty when added by hand. */
  managed_by?: string
  created_at?: string
  user: User
}

export interface AdminWorkspaceDetail {
  id: number
  name: string
  display_name?: string
  description?: string
  owner_id: number
  privileged: boolean
  system: boolean
  plan_id?: number | null
  organization_id?: number | null
  organization_name?: string
  /** The plan's location list is ignored (it would intersect to nothing) and the console shows it locked. */
  placement_pinned?: boolean
  /** A hold: '' none, read_only or suspended (an admin's), or frozen (a migration's). */
  restriction?: WorkspaceRestriction
  restriction_reason?: string
  restriction_until?: string | null
  restricted_at?: string | null
  created_at: string
  owner_name: string
  owner_email: string
  apps_count: number
  databases_count: number
  stacks_count: number
  volumes_count: number
  networks_count: number
  members_count: number
  members: AdminWorkspaceMember[]
  recent_events: AdminEvent[]
}

export interface PlatformMetrics {
  total_users: number
  active_users: number
  admin_users: number
  total_workspaces: number
  total_applications: number
  total_databases: number
  total_stacks: number
  total_volumes: number
  total_nodes: number
  // The rest are swarm members without an agent.
  online_nodes: number
  offline_nodes: number
  cordoned_nodes: number
  total_clusters: number
  swarm_clusters: number
  // Clusters whose node was converted from port-forward and still awaits a gateway decision.
  clusters_awaiting_gateway: number
  total_routes: number
  active_sessions: number
  running_containers: number
  total_containers: number
  connected_workers: number
  workers: WorkerInfo[] | null
  shared_runners: number
  shared_runners_online: number
  workspace_runners: number
  workspace_runners_online: number
  storage_declared_bytes: number
  storage_used_bytes: number
  uptime_seconds: number
  goroutines: number
  memory_alloc_bytes: number
  version: string
  commit: string
  network_pool?: NetworkPoolStats | null
  // Absent when per-node clients are not wired; capacity is collected on a TTL, not every stream tick.
  fleet?: FleetCapacity | null
  storage_classes: StorageClassStats
  signals: PlatformSignals
}

// NetworkPoolStats is the managed network subnet pool's utilization.
export interface FleetCapacity {
  cpu_cores: number
  memory_bytes: number
  // An unreachable node is absent from the totals rather than counted as zero.
  nodes_counted: number
  nodes_total: number
  // A reservation floor, not utilization, and blind to workloads that set no limit.
  committed_nano_cpus: number
  committed_memory_bytes: number
  // Disk behind each node's Docker data root, summed.
  storage_bytes: number
  storage_free_bytes: number
  // nodes_sampled 0 means "unknown", not "idle".
  cpu_percent: number
  memory_used_bytes: number
  nodes_sampled: number
}

export interface StorageClassStats {
  total: number
  managed: number
  capacity_bytes: number
  available_bytes: number
  fullest_name?: string
  fullest_pct?: number
  unmeasured: number
}

export interface PlatformSignals {
  certs_expiring_soon: number
  certs_expired: number
  firing_alerts: number
  last_backup_at?: string | null
  last_backup_failed: boolean
}

// ClusterCapacity is the sum of a cluster's nodes, derived on read from what the node sweep stored.
export interface ClusterCapacity {
  nodes: number
  nodes_measured: number
  cpu_cores: number
  memory_bytes: number
  storage_bytes: number
  storage_free_bytes: number
  nodes_with_usage: number
  cpu_percent: number
  mem_used_bytes: number
}

export interface NetworkPoolStats {
  used: number
  available: number
  total: number
}

export interface WorkerInfo {
  host: string
  pid: number
  type: 'embedded' | 'standalone'
  concurrency: number
  queues: Record<string, number>
  active_tasks: number
  status: string
  started: string
}

export interface AdminEvent {
  id: number
  actor_id?: number | null
  actor?: AuditActor
  workspace_id?: number | null
  action: string
  target_type: string
  target_id: string
  ip_address: string
  metadata?: Record<string, unknown>
  created_at: string
}

export interface PlatformSetting {
  id: number
  key: string
  value: string
  type: 'string' | 'int' | 'bool' | 'json'
  updated_at?: string
  /** Set by an environment variable, so an edit here would revert at the next restart. */
  pinned?: boolean
}

// UpdateInfo is the cached result of the daily release check (GET /admin/update).
export interface UpdateInfo {
  current_version: string
  latest_version?: string
  release_url?: string
  published_at?: string
  /** False when up to date, when checks are disabled, or when this exact version was dismissed. */
  update_available: boolean
  /** The release fixes a vulnerability; the notice is shown prominently. */
  security?: boolean
  enabled: boolean
  checked_at?: string
  /** Set when the last check failed — "cannot reach GitHub" must not read as "up to date". */
  last_error?: string
}

import type { DriftItem } from './nodes'

export interface JobStatus {
  kind?: string // backup | cronjob
  id: number
  name: string
  schedule: string
  running: boolean
  last_run_at?: string | null
  last_error?: string
  next_run_at?: string | null
  /** Held back by maintenance that pauses work. */
  paused?: boolean
  skipped_at?: string | null
}

// --- Control manager (platform-wide reconciliation) -------------------------

export type ControlManagerMode = 'off' | 'observe' | 'enforce'

export type ReconcilePolicy = 'inherit' | 'off' | 'observe' | 'enforce'

// Miabi never restores a backup itself; the report points an operator at one.
export interface RestoreSuggestion {
  from: 'volume-backup' | 'recovery-point'
  // available is false when there is no completed backup to restore — the worst case, said out loud.
  available: boolean
  backup_id?: number
  ref?: string
  created_at?: string
  size_bytes?: number
}

export interface ControlManagerFinding extends DriftItem {
  // Stable across container ids, so a restore names the workload rather than one container.
  key: string
  workspace_id: number
  server_id: number
  cluster_id: number
  first_seen_at: string
  last_seen_at: string
  // confirmed is false until two consecutive checks agree; only confirmed findings are reported or acted on.
  confirmed: boolean
  restore?: RestoreSuggestion
  blocked?: boolean
  blocked_reason?: string
  attempts?: number
  next_attempt_at?: string
  breaker_open?: boolean
  // What confirmed it: the one-minute sweep, or a container event followed by a check of that app.
  trigger?: 'sweep' | 'event' | 'manual'
}

// Names only: the platform admin is not a member of the workspace the workload belongs to.
export interface ControlManagerFindingDetail extends ControlManagerFinding {
  stopped_at?: string
  exit_code?: number
  restorable: boolean
  refused_reason?: string
  workspace?: { id: number; name: string; display_name?: string; owner_name?: string }
  node?: { id: number; name: string }
  cluster?: { id: number; name: string }
  history: ControlManagerFindingAction[]
  notified_at?: string
}

export interface ControlManagerFindingAction {
  at: string
  action: 'restore' | 'start' | 'breaker_open' | 'notify' | string
  actor: string
  detail?: string
}

export interface ControlManagerRestoreResult {
  key: string
  name: string
  action?: 'redeploy' | 'start' | 'gateway_ensure'
  outcome: 'started' | 'refused' | 'failed'
  reason?: string
  deployment_id?: number
}

// The volume holding its data is gone, so only a restore brings it back.
export interface ControlManagerBlockedApp {
  app_id: number
  name?: string
  reason: string
}

// Its workloads are unknown rather than missing.
export interface ControlManagerSkip {
  scope: 'node' | 'cluster'
  id: number
  reason: string
}

export interface ControlManagerStatus {
  mode: ControlManagerMode
  last_sweep_at?: string | null
  sweep_ms: number
  findings: ControlManagerFinding[]
  blocked: ControlManagerBlockedApp[]
  skipped: ControlManagerSkip[]
}

// JobStats is the scheduled-jobs dashboard summary (computed over all jobs).
export interface JobStats {
  total: number
  running: number
  failed: number
  ok: number
  by_kind: Record<string, number>
}

export type OAuthProviderType = 'google' | 'oidc'

export interface OAuthProvider {
  id: number
  name: string
  /** "console" when Miabi Console configures this provider. */
  managed_by?: string
  display_name: string
  type: OAuthProviderType
  issuer?: string
  auth_url?: string
  token_url?: string
  userinfo_url?: string
  scopes?: string
  enabled: boolean
  hidden: boolean
  auto_register: boolean
  allow_unverified_email?: boolean
  allowed_domains?: string
  email_claim?: string
  name_claim?: string
  username_claim?: string
  default_workspace_id?: number | null
  default_role?: string
  /** The organization accounts registered through this provider belong to; null = the default one. */
  organization_id?: number | null
  /** Enterprise group mapping: the userinfo claim holding groups; empty turns it off. */
  groups_claim?: string
  /** Enables structured groups "<prefix>:<workspace>:<role>". */
  group_prefix?: string
  created_at?: string
}

export interface OAuthGroupMapping {
  id?: number
  group: string
  system_admin: boolean
  workspace_id?: number | null
  workspace_role?: '' | WorkspaceRole
}

export interface PublicProvider {
  name: string
  display_name: string
  type: OAuthProviderType
}

export interface ProvidersResponse {
  providers: PublicProvider[]
  sso_available: boolean
}

// SSODiscovery names the provider resolved from an email's domain.
export interface SSODiscovery {
  name: string
  display_name: string
  type: OAuthProviderType
}

// --- SIEM audit streaming (Enterprise) ---

export type SIEMSink = 'syslog' | 'webhook'

export interface SIEMConfig {
  id: number
  name: string
  sink: SIEMSink
  endpoint: string
  format: 'json' | 'cef'
  enabled: boolean
  last_shipped_id: number
  last_error: string
  last_shipped_at?: string | null
  created_at?: string
  updated_at?: string
}

export type WorkspaceRole = 'owner' | 'admin' | 'developer' | 'viewer'

export interface Workspace {
  id: number
  uid?: string
  /** The unique handle (URL/CLI/docker name). Lowercase [a-z0-9-]. */
  name: string
  /** Free-text label shown in the UI. Prefer this for display. */
  display_name?: string
  description?: string
  owner_id: number
  privileged?: boolean
  /** The built-in platform workspace, which cannot be renamed or deleted. */
  system?: boolean
  /** The requesting user's role in this workspace (from the list endpoint). */
  role?: WorkspaceRole
  /** A hold: '' none, read_only or suspended (an admin's), or frozen (a migration's). */
  restriction?: WorkspaceRestriction
  restriction_reason?: string
  restriction_until?: string | null
  restricted_at?: string | null
  created_at?: string
}

export type WorkspaceRestriction = '' | 'read_only' | 'suspended' | 'frozen'


export interface Registry {
  id: number
  workspace_id: number
  name: string
  display_name?: string
  server: string
  username: string
  has_secret: boolean
  /** Set when the credential references the vault instead of storing its own copy. */
  secret_ref?: string
  created_at?: string
}

export type GitAuthType = 'public' | 'token' | 'ssh'

export interface GitRepository {
  id: number
  workspace_id: number
  name: string
  display_name?: string
  url: string
  auth_type: GitAuthType
  username: string
  has_secret: boolean
  /** Set when the credential references the vault instead of storing its own copy. */
  secret_ref?: string
  /** miabi.io/managed-by is "gitops" or "apply" when a manifest declares the credential. */
  metadata?: Record<string, string>
  /** Recorded on create, URL/credential change and explicit test, never on a read, so lists do not re-probe remotes. */
  connection_status?: GitConnectionStatus
  /** Why the last check failed; empty when it succeeded. */
  connection_error?: string
  connection_checked_at?: string
  created_at?: string
  /** Who clones this repository; an empty list marks a repository nothing uses any more. */
  used_by?: GitRepositoryUser[]
}

export interface GitRepositoryUser {
  kind: 'application' | 'gitsource' | 'pipeline'
  id: number
  name: string
}

/** `unknown` = never checked (or the target changed since). */
export type GitConnectionStatus = 'unknown' | 'ok' | 'failed'

export interface Webhook {
  id: number
  workspace_id: number
  name: string
  url: string
  events: string[]
  headers?: Record<string, string>
  enabled: boolean
  has_secret: boolean
  // secret is returned in cleartext only in the create response.
  secret?: string
  created_at?: string
  updated_at?: string
}

export type WebhookDeliveryStatus = 'success' | 'failed'

export interface WebhookDelivery {
  id: number
  webhook_id: number
  workspace_id: number
  event: string
  status: WebhookDeliveryStatus
  http_status_code: number
  error_message?: string
  attempt: number
  created_at: string
}

export type NotificationChannelType = 'telegram' | 'slack' | 'discord'

export interface NotificationChannel {
  id: number
  workspace_id: number
  type: NotificationChannelType
  name: string
  // config holds transport settings; secret values are masked by the API.
  config: Record<string, string>
  events: string[]
  enabled: boolean
  created_at?: string
  updated_at?: string
}

export type AppEventSeverity = 'info' | 'warning' | 'error'

// subject_type says which id is meaningful; the other is 0.
export type EventSubjectType = 'app' | 'database'

export interface AppEvent {
  id: number
  workspace_id: number
  subject_type: EventSubjectType
  application_id: number
  database_id?: number
  type: string
  severity: AppEventSeverity
  message: string
  metadata?: Record<string, string>
  actor_id?: number
  created_at: string
  application_name?: string
  database_name?: string
}

export interface AppPort {
  id?: number
  application_id?: number
  container_port: number
  protocol: 'tcp' | 'udp'
  scheme?: 'http' | 'https' // L7 protocol the container speaks (Gateway backend URL)
  name?: string
  // Request-only: the server records the primary as Application.port.
  primary?: boolean
}

// NodePortUsage is one host port published on a node, with its owning container.
export interface NodePortUsage {
  host_port: number
  private_port: number
  protocol: string
  container: string
  container_id: string
  managed: boolean
}

export type PortBindingStatus = 'pending' | 'approved' | 'rejected'

export interface PortBinding {
  id: number
  workspace_id: number
  application_id: number
  container_port: number
  protocol: 'tcp' | 'udp'
  host_port: number
  status: PortBindingStatus
  server_id?: number
  requested_by: number
  reviewed_by?: number
  review_note?: string
  admin_adopted: boolean
  created_at: string
}

export type SecurityPolicyKind = 'ports' | 'admin_access'

// AdminAccessSpec gates the platform console behind a second factor; durations are Go duration strings.
export interface AdminAccessSpec {
  v: 1
  required: boolean
  factors: 'totp'[]
  ttl: string
  idle_timeout: string
  sensitive_window: string
  max_attempts: number
  lockout: string
  allowed_ips?: string[]
}
export type SecurityScopeType = 'platform' | 'plan' | 'organization' | 'workspace'
export type SecurityPolicyMode = 'off' | 'audit' | 'enforce'

// SecurityPolicy is one rule at one scope; spec is the kind's JSON document as a string.
export interface SecurityPolicy {
  id: number
  kind: SecurityPolicyKind
  scope_type: SecurityScopeType
  scope_id: number
  mode: SecurityPolicyMode
  allow_exceptions: boolean
  spec: string
  version: number
  updated_by?: number
  created_at: string
  updated_at: string
}

export interface PortRange {
  from: number
  to: number
  protocols?: ('tcp' | 'udp')[]
}

export type PortsSpecMode = 'approval' | 'auto_approve_in_range' | 'reject_all'
export type PortsExisting = 'keep' | 'report' | 'revoke'

export interface PortsSpec {
  v: 1
  mode: PortsSpecMode
  allowed_ranges?: PortRange[]
  bind_address?: string
  // Absent means true: privileged workspaces skip the rule unless told otherwise.
  privileged_bypass?: boolean
  existing?: PortsExisting
}

export type ApprovedBinding = PortBinding & { app_name: string }

export interface SecurityStatus {
  entitled: boolean
  mutable: boolean
  enabled: boolean
}

export type SecurityDecision = 'deny' | 'would_deny' | 'change'

export interface SecurityEventCount {
  kind: string
  decision: SecurityDecision
  count: number
}

export interface SecurityOverview extends SecurityStatus {
  events_24h: SecurityEventCount[]
  privileged_workspaces: number
  ports: {
    policy?: SecurityPolicy
    spec?: PortsSpec
    approved: number
    all_interfaces: number
    pending: number
    grandfathered: number
    bindings?: ApprovedBinding[]
  }
}

export interface SecurityEvent {
  id: number
  created_at: string
  kind: 'ports' | 'policy'
  action: string
  decision: SecurityDecision
  user_id?: number
  workspace_id?: number
  resource?: string
  policy_id?: number
  scope?: string
  reason?: string
}

export interface SavePolicyInput {
  kind: SecurityPolicyKind
  scope_type: SecurityScopeType
  scope_id: number
  mode: SecurityPolicyMode
  allow_exceptions: boolean
  spec: string
}

export interface WorkspacePortPolicy {
  requests_allowed: boolean
  mode: string
  auto_approve_ranges?: PortRange[]
  reason?: string
}

export type AppStatus = 'created' | 'deploying' | 'running' | 'stopping' | 'stopped' | 'deleting' | 'failed'

// `status` is finer-grained than AppStatus.
export interface LiveStatus {
  status: string // running|restarting|unhealthy|starting|exited|stopped|paused|created|no_container
  container_state?: string
  health?: string
  running: boolean
  restarting: boolean
  restart_count: number
  exit_code: number
  started_at?: string
  uptime_seconds: number
  has_container: boolean
  stored_status: AppStatus
  stats?: StatsSample
  networks?: ContainerNetwork[]
  // Desired and running replicas, for a service or a replicated container app.
  service_replicas?: number
  service_running_tasks?: number
}

export interface DBLiveStatus {
  status: string // stored lifecycle, or live-derived when running (running|unhealthy|starting|restarting|exited|stopped|...)
  stored_status: DBStatus
  container_state?: string
  health?: string
  running: boolean
  restarting: boolean
  restart_count: number
  exit_code: number
  started_at?: string
  uptime_seconds: number
  has_container: boolean
  // The node was deleted: nothing runs whatever the stored status says, so stop/delete stay allowed.
  node_missing?: boolean
  upgrade?: UpgradeProgress
  stats?: StatsSample
}

// IPs change on redeploy; prefer the stable hostname/alias.
export interface ContainerNetwork {
  name: string
  ip_address: string
  // Absent on a single-stack network; shows whether the container actually got a v6 address.
  ipv6_address?: string
  gateway?: string
}

export interface AppOverview {
  status: AppStatus
  source_type: 'image' | 'git'
  image?: string
  tag?: string
  git_repo?: string
  current_version: number
  current_image?: string
  hostname: string
  stack_hostname?: string
  redeploy_required: boolean
  volumes_count: number
  routes_count: number
  networks_count: number
  env_count: number
  created_at: string
  /** The last deployment that SHIPPED — absent for an app never deployed. */
  last_deploy?: LastDeploy
  /** The last start/stop/restart. Distinct from last_deploy: a restart runs the SAME release. */
  last_lifecycle?: LastLifecycle
  recent_events: AppEvent[]
}

export interface LastLifecycle {
  action: 'start' | 'stop' | 'restart'
  at: string
  by_user_id?: number
  /** Empty when the acting user has since been deleted. */
  by_name?: string
}

/** Enough of a deployment to say when the running code last changed, and who asked for it. */
export interface LastDeploy {
  id: number
  number: number
  at: string
  trigger?: string
  by_user_id?: number
  /** Empty for a machine trigger, and for a user who has since been deleted. */
  by_name?: string
}

export interface AppMount {
  volume_id: number
  docker_name: string
  path: string
  host_preset?: string
  // config_key names a single file; empty projects every file under path.
  config_id?: number
  config_key?: string
  mode?: string
  read_only?: boolean
}

export interface HostMountPreset {
  key: string
  label: string
  description: string
  source: string
  default_target: string
  default_read_only: boolean
  allow_read_only: boolean
  danger: string
}

export interface NodePlacement {
  name: string
  tasks: number
}

export interface AppReplica {
  id: number
  slot: number
  canary: boolean
  server_id: number | null
  node_name?: string
  container_id?: string
  alias?: string
  desired_state: 'running' | 'shutdown'
  state: 'pending' | 'assigned' | 'starting' | 'running' | 'unhealthy' | 'failed' | 'lost' | 'stopped'
  message?: string
  restarts: number
  last_exit_code?: number
  release?: number
}

export interface AppLiveSummary {
  status: string
  health?: string
  ready: number
  desired: number
  restart_count: number
  uptime_seconds: number
}

export interface Application {
  // Advisory notes returned by a create or update that still succeeded.
  warnings?: string[]
  last_deployed_at?: string | null // latest successful deploy; list responses only
  live?: AppLiveSummary
  id: number
  workspace_id: number
  server_id?: number
  server_name?: string
  node?: string
  node_pinned?: boolean
  /** Name of the GitOps project that manages the app; filled on the detail read. */
  gitops_source_name?: string
  cluster_id?: number
  // Where Swarm actually scheduled the running tasks.
  nodes?: NodePlacement[]
  // Absent for a single container, or when the swarm could not be asked.
  running_replicas?: number
  desired_replicas?: number
  display_name: string
  name: string
  alias?: string
  icon?: string
  source_type: 'image' | 'git'
  image: string
  tag?: string
  git_repo?: string
  git_ref?: string
  build_method?: BuildMethod
  builder?: string
  buildpacks?: string[]
  build_env?: Record<string, string>
  /** Build context inside the repository; dockerfile is relative to it. */
  source_path?: string
  dockerfile?: string
  build_target?: string
  /** A value with a `${{ secrets.NAME }}` reference is passed as a build secret, not a build arg. */
  build_args?: Record<string, string>
  registry_id?: number | null
  git_repository_id?: number | null
  stack_id?: number | null
  stack?: Stack | null
  command?: string[]
  entrypoint?: string[]
  metadata?: Record<string, string>
  annotations?: Record<string, string>
  network_ids?: number[]
  networks?: Network[]
  ports?: AppPort[]
  port?: number
  status: AppStatus
  current_release_id?: number | null
  redeploy_required?: boolean
  miabi_env_disabled?: boolean
  deploy_strategy?: DeployStrategy
  canary_initial_weight?: number
  canary_step_weight?: number
  canary_step_interval_seconds?: number
  canary_release_id?: number | null
  canary_weight?: number
  canary_paused_at?: string | null
  canary_pause_reason?: '' | 'errors'
  canary_guard_off?: boolean
  canary_next_step_at?: string | null
  // Enterprise: `manual` lets the rules steer traffic and clears on promote/abort; the mode itself persists.
  canary_mode?: CanaryMode
  canary_exclusive?: boolean
  canary_priority?: number
  canary_match?: CanaryMatchRule[]
  memory_bytes?: number
  nano_cpus?: number
  // Gated by the plan's allow_gpu; gpu_count is whole devices.
  gpu_count?: number
  gpu_kind?: string
  // Empty = the toolkit default (compute, utility).
  gpu_capabilities?: string[]
  // Like `docker run --user`; empty keeps the image's own user.
  run_as_user?: string
  add_capabilities?: string[]
  devices?: string[]
  // Hardening on top of the workspace's security profile.
  read_only_root_filesystem?: boolean
  no_new_privileges?: boolean
  drop_capabilities?: string[]
  restart_policy?: RestartPolicy
  image_pull_policy?: ImagePullPolicy
  // How much the control manager may do about this app, overriding the platform mode.
  reconcile_policy?: ReconcilePolicy
  restart_external_stops?: boolean
  runtime_kind?: RuntimeKind
  replicas?: number
  placement_constraints?: string[]
  update_config?: ServiceUpdateConfig
  healthcheck_type?: HealthcheckType
  healthcheck_http_path?: string
  healthcheck_port?: number
  healthcheck_command?: string
  healthcheck_interval_seconds?: number
  healthcheck_timeout_seconds?: number
  healthcheck_retries?: number
  healthcheck_start_period_seconds?: number
  mounts?: AppMount[]
  created_at?: string
}

export type RuntimeKind = 'container' | 'service'

// What switching an app's runtime would do (POST /apps/{id}/runtime, dry_run), and what stops it.
export interface RuntimePreflight {
  from: RuntimeKind
  to: RuntimeKind
  replicas: number
  server_id: number
  strategy: DeployStrategy
  redeploy: boolean
  blockers: string[]
  warnings: string[]
}

export interface ChangeRuntimeResult {
  preflight: RuntimePreflight
  deployment?: Deployment
}

// ServiceUpdateConfig tunes the Swarm rolling update for a service app.
export interface ServiceUpdateConfig {
  parallelism?: number
  delay_seconds?: number
}

export type DeployStrategy = 'recreate' | 'rolling' | 'canary'

export type CanaryMode = 'auto' | 'manual'

export type CanaryMatchSource = 'header' | 'query' | 'cookie' | 'ip'
export type CanaryMatchOperator =
  | 'equals'
  | 'not_equals'
  | 'contains'
  | 'not_contains'
  | 'starts_with'
  | 'ends_with'
  | 'regex'
  | 'in'

// All of an app's rules must hold.
export interface CanaryMatchRule {
  source: CanaryMatchSource
  name: string
  operator: CanaryMatchOperator
  value: string
}

export interface CanaryRoutingPayload {
  mode: CanaryMode
  exclusive: boolean
  priority: number
  match: CanaryMatchRule[]
}

// Advisory: the save happened, but something outside Miabi must hold for the rules to mean what they say.
export interface CanaryRoutingResult {
  message: string
  warnings?: string[]
}

export interface CanaryPreviewRuleResult {
  rule: CanaryMatchRule
  actual: string
  matched: boolean
}

// `split` means the gateway picks by weight, so canary_chance is the canary's share of such requests.
export interface CanaryPreview {
  backend: 'stable' | 'canary' | 'split'
  canary_chance: number
  matched: boolean
  reason: string
  rules?: CanaryPreviewRuleResult[]
}

export type RestartPolicy = 'no' | 'always' | 'unless-stopped' | 'on-failure'
export type ImagePullPolicy = 'always' | 'if-not-present' | 'never'
// auto uses the Dockerfile if present, else Cloud Native Buildpacks.
export type BuildMethod = 'auto' | 'dockerfile' | 'buildpack'
export type HealthcheckType = 'image' | 'none' | 'http' | 'command'

export interface ResourceLimits {
  max_cpu_cores: number
  max_memory_mb: number
}

export type DeploymentStatus = 'pending' | 'building' | 'deploying' | 'succeeded' | 'running' | 'failed'

// Full stored logs of a finished deployment (load-once, JSON — not the SSE tail).
export interface DeploymentLogHistory {
  status: string
  lines: string[]
  truncated: boolean
}

export interface Deployment {
  id: number
  // Per-application, independent of the global id; mirrors Release.version.
  number: number
  application_id: number
  container_id?: string
  status: DeploymentStatus
  image: string
  /** The pipeline build's version tag, e.g. v1.4.2. */
  image_tag?: string
  /** The run whose deploy step created this deployment. */
  pipeline_run_id?: number
  trigger: string
  error?: string
  current?: boolean
  created_at: string
  triggered_by_id?: number
  /** Resolved by a join; empty for a machine trigger or a deleted user. */
  triggered_by_name?: string
  strategy?: string
  /** Absent when the deployment ran no pre-release Job; status is the latest run's. */
  pre_release?: { runs: number; status: JobRunStatus }
}

export interface Release {
  id: number
  version: number
  image: string
  /** The image's version tag, e.g. v1.4.2; `version` is the release revision. */
  image_tag?: string
  container_id?: string
  active: boolean
  pinned: boolean
  created_at: string
}

export interface AppHealth {
  id: number
  name: string
  display_name: string
  status: AppStatus
  health: 'healthy' | 'unhealthy' | 'unknown'
  server_id: number
  server_name?: string
  // Observed engine state, sent only when the overview is read with live; absent means not inspected.
  live_status?: string
  created_at?: string
}

export interface RecentEvent extends AppEvent {
  app_name: string
  app_display_name: string
}

export interface Overview {
  apps: AppHealth[] | null
  total_apps: number
  running: number
  failed: number
  databases: number
  stacks: number
  recent_events: RecentEvent[] | null
}

export interface AppEnvVar {
  id: number
  key: string
  value: string
  is_secret: boolean
}

export interface Network {
  id: number
  workspace_id: number
  name: string
  display_name?: string
  docker_name: string
  driver: string
  internal: boolean
  is_default: boolean
  subnet?: string
  created_at?: string
}

// The stored row is what Miabi asked for; these fields are what the engine actually created.
export interface NetworkNodePresence {
  node_id: number
  node_name: string
  reachable: boolean
  exists: boolean
  subnet?: string
  scope?: string
  /** The copy's subnet differs from the pool's. */
  drifted?: boolean
}

export interface NetworkDetail extends Network {
  /** True when any node checked has the network; an overlay appears on a node only once something attaches. */
  exists: boolean
  /** Subnet and gateway are the pool's, identical on every node. */
  pool_managed: boolean
  subnet?: string
  gateway?: string
  ipv6_subnet?: string
  ipv6_gateway?: string
  enable_ipv6: boolean
  scope?: string
  /** The control plane and every node one of the network's apps or databases runs on. */
  nodes: NetworkNodePresence[]
  /** An app or database is attached, so Delete is refused. */
  in_use: boolean
  app_count: number
  database_count: number
}

// ipv6_enabled is what the operator asked for; ipv6_active is what Miabi could actually apply.
export interface TelemetryStatus {
  enabled: boolean
}

export interface NetworkingInfo {
  ipv6_enabled: boolean
  ipv6_active: boolean
  ipv6_ula_prefix?: string
  ipv6_reason?: string
  pool_cidr?: string
  subnet_prefix?: number
  /** False when the allocator could not start, so networks use Docker's own pool. */
  pool_enabled: boolean
  pool_used: number
  pool_total: number
  proxy_network?: string
  proxy_subnet?: string
  /** configured (MIABI_PROXY_SUBNET), control-plane (copied from its network) or default. */
  proxy_subnet_source?: 'configured' | 'control-plane' | 'default'
}

export interface NetworkFinding {
  severity: 'error' | 'warning' | 'info'
  kind: string
  network: string
  expected?: string
  actual?: string
  message: string
  /** An orphan Miabi created, which the remove action accepts. */
  removable?: boolean
}

export interface OrphanRemoveResult {
  network: string
  removed: boolean
  /** The network's reserved pool subnet went back to the pool. */
  released?: boolean
  error?: string
}

/** One node's networks compared with what Miabi expects; unreachable nodes carry the error instead. */
export interface NetworkNodeReport {
  node_id: number
  node_name: string
  cluster_id: number
  cluster_name?: string
  reachable: boolean
  error?: string
  networks: number
  findings: NetworkFinding[]
}

export interface NetworkFabricReport {
  checked_at: string
  clusters: { cluster_id: number; cluster_name: string; findings: NetworkFinding[] }[] | null
  nodes: NetworkNodeReport[]
  /** The network actually holding each reserved pool subnet, found on the nodes. */
  reserved: { subnet: string; network: string; node_id: number; node_name: string }[]
}

/** One subnet of the pool's ledger, with the workspace, network and node it belongs to. */
export interface NetworkAllocation {
  id: number
  docker_name: string
  subnet: string
  gateway: string
  kind: 'workspace' | 'stack' | 'overlay' | 'gateway' | 'reserved' | string
  node_id: number
  node_name?: string
  workspace_id: number
  workspace_name?: string
  owner_name?: string
  created_at: string
}

export interface StackStatusCounts {
  total: number
  running: number
  stopped: number
  failed: number
  other: number
}

export interface StackEnvVar {
  id: number
  stack_id: number
  key: string
  value: string
  is_secret: boolean
  /** Member apps that define the same key; their value wins over the stack's. */
  overridden_by?: string[]
}

export interface Stack {
  id: number
  workspace_id: number
  name: string
  display_name?: string
  docker_name: string
  description?: string
  apps?: Application[]
  app_count?: number
  status?: StackStatusCounts
  metadata?: Record<string, string>
  annotations?: Record<string, string>
  created_at?: string
}

export type RouteTLSMode = 'none' | 'acme' | 'custom'

// offline means disabled or a host's domain is unverified.
export type RouteStatus = 'pending' | 'live' | 'offline' | 'error'

export interface ReleaseHealth {
  status: string
  running: number
  desired: number
}

// GET …/routes/{id}/flow: the route as a request travels it.
export interface RouteFlow {
  route: {
    id: number
    name: string
    display_name?: string
    status: RouteStatus
    status_reason?: string
    enabled: boolean
    generated: boolean
    path: string
    rewrite?: string
    methods: string[]
    exploit_protection: boolean
    has_advanced_config: boolean
    serving: boolean
    serving_reason?: string
    suspended: boolean
    maintenance: { enabled: boolean; status_code: number; has_message: boolean; has_html: boolean }
  }
  app: { id: number; name: string; status: string; runtime_kind: string; port: number; scheme: string; deployed: boolean }
  hosts: {
    host: string
    domain?: string
    domain_id?: number
    registered: boolean
    verified: boolean
    banned: boolean
    external?: boolean
    cert_covers?: boolean
  }[]
  tls: { mode: 'acme' | 'custom' | 'domain' | 'external' | 'none'; provider?: string; certificate_id?: number; certificate_name?: string; not_after?: string; domain?: string; note?: string }
  gateway: { kind: 'platform' | 'cluster' | 'edge'; server_id?: number; server_name?: string; cluster?: string }
  chain: {
    id?: number
    name: string
    type?: string
    display_name?: string
    category?: string
    early_status: number[]
    paths: string[]
    missing?: boolean
  }[]
  siblings: {
    route_id: number
    name: string
    display_name?: string
    path: string
    app_id: number
    app_name?: string
    shared_hosts: string[]
    relation: 'narrower' | 'broader' | 'separate'
  }[]
  backends: {
    role: 'stable' | 'canary'
    /** Empty when the gateway addresses each replica itself. */
    endpoint: string
    /** The release's share of the traffic, in percent. */
    weight: number
    balancer?: 'gateway' | 'swarm'
    replicas?: { number: number; node?: string; state: string; message?: string; release?: number; serving: boolean; endpoint?: string }[]
    match?: CanaryMatchRule[]
    exclusive?: boolean
    priority?: number
    release?: { id: number; version: number; image: string; image_tag?: string; digest?: string; created_at: string }
    health?: ReleaseHealth
  }[]
  canary?: {
    mode: 'auto' | 'manual'
    weight: number
    paused: boolean
    pause_reason?: '' | 'errors'
    guard_off: boolean
    step_weight: number
    interval_seconds: number
    next_step_at?: string
    next_weight: number
    promotes_next: boolean
  }
}

export interface RouteStats {
  enabled: boolean
  range: { since: string; until: string }
  requests: number
  per_minute: number
  visitors: number
  status: { s2xx: number; s3xx: number; s4xx: number; s5xx: number }
  codes: Record<string, number>
  p95_ms: number
  avg_ms: number
  avg_gateway_ms: number
  series: { t: string; requests: number; errors: number }[]
  variants?: Partial<Record<'stable' | 'canary', VariantStats>>
}

export interface VariantStats {
  requests: number
  share: number
  s4xx: number
  s5xx: number
  error_rate: number
  p95_ms: number
  avg_ms: number
}

export interface RouteTraceRequest {
  scheme?: 'http' | 'https'
  method?: string
  host?: string
  path: string
  headers?: Record<string, string>
  ip?: string
}

export interface RouteTraceStep {
  stage: 'visitors' | 'gateway' | 'middleware' | 'split' | 'backend'
  code: string
  outcome: 'pass' | 'stop' | 'skip' | 'note' | 'fork'
  index?: number
  status?: number
  params?: Record<string, string>
  detail: string
}

export interface RouteTrace {
  method: string
  url: string
  steps: RouteTraceStep[]
  result: {
    kind: 'app' | 'redirect' | 'early_answer' | 'maintenance' | 'other_route' | 'no_route' | 'not_served' | 'no_replica'
    status?: number
    backend?: 'stable' | 'canary' | 'split'
    canary_chance?: number
    upstream_path?: string
    location?: string
    route_id?: number
    route_name?: string
    detail: string
  }
}

export interface RouteMaintenance {
  enabled: boolean
  status_code?: number
  message?: string
  html?: string
}

export interface Route {
  id: number
  workspace_id: number
  application_id: number
  name: string
  display_name?: string
  path: string
  hosts?: string[]
  methods?: string[]
  middlewares?: string[]
  rewrite?: string
  target_port: number
  tls_mode: RouteTLSMode
  certificate_id?: number | null
  advanced_config?: string
  enabled: boolean
  exploit_protection?: boolean
  maintenance?: RouteMaintenance
  // Reconciled from the app's External Access card, so the Routes UI shows it read-only.
  generated?: boolean
  // Whether Goma serves the route, not upstream health.
  status?: RouteStatus
  status_reason?: string
  synced_at?: string | null
  has_custom_cert: boolean
  // What the gateway serves: the route's own certificate, or one inherited from its domain.
  effective_certificate_id?: number | null
  effective_certificate_name?: string
  certificate_source?: 'route' | 'domain'
  certificate_domain?: string
  // Why the domain's certificate was not inherited.
  certificate_note?: string
  // The IPv4 address, or the IPv6 one when there is none.
  dns_target?: string
  dns_target_ipv6?: string
  dns_hostname?: string
  // The records that point this route's hosts at its gateway: what Miabi writes for a managed domain.
  dns_records?: AddressRecord[]
  // Actual upstream endpoints the gateway uses. Populated on read.
  backends?: string[]
  created_at?: string
  updated_at?: string
}

export interface Certificate {
  id: number
  workspace_id: number
  name: string
  display_name?: string
  common_name: string
  dns_names?: string[]
  issuer: string
  not_before: string
  not_after: string
  serial_hex: string
  // Managed (ACME) fields. source is 'imported' (default) or 'acme'.
  source?: 'imported' | 'acme'
  dns_provider_id?: number | null
  requested_names?: string[]
  issue_attempts?: number
  next_retry_at?: string | null
  auto_renew?: boolean
  status?: 'active' | 'issuing' | 'failed'
  last_error?: string
  metadata?: Record<string, string>
  created_at?: string
  updated_at?: string
}

export interface IssueCertificateInput {
  domain_id: number
  name?: string
  include_wildcard?: boolean
  auto_renew?: boolean
}

export interface Middleware {
  id: number
  workspace_id: number
  name: string
  display_name?: string
  type: string
  paths?: string[]
  rule?: Record<string, unknown>
  created_at?: string
}

// --- Middleware catalog (curated security policies) ---

export type MiddlewareFieldType =
  | 'string'
  | 'int'
  | 'bool'
  | 'string[]'
  | 'int[]'
  | 'duration'
  | 'enum'
  | 'users'
  | 'map'
  // A []string of Goma "source: target" mappings, edited as two inputs per row.
  | 'pairs'
  | 'object'
  | 'list'

export interface MiddlewareField {
  key: string
  label: string
  type: MiddlewareFieldType
  required?: boolean
  secret?: boolean
  default?: unknown
  options?: string[]
  help?: string
  // Sub-schema for `list` rows and structured `object` groups.
  fields?: MiddlewareField[]

  // Supplied per field by the server catalog so one editor can label different key/value rows.
  placeholder?: string
  key_label?: string
  value_label?: string
  key_placeholder?: string
  value_placeholder?: string
  add_label?: string
  value_optional?: boolean
}

export interface MiddlewareDescriptor {
  type: string
  display_name: string
  description: string
  category: 'access' | 'security' | 'traffic' | 'transform' | 'observability'
  min_gateway_version?: string
  fields: MiddlewareField[]
}

export interface MiddlewarePreset {
  key: string
  display_name: string
  description: string
  type: string
  rule: Record<string, unknown>
}

export interface MiddlewareCatalog {
  types: MiddlewareDescriptor[]
  presets: MiddlewarePreset[]
}

export type DBEngine = 'postgres' | 'mysql' | 'mariadb' | 'redis' | 'mongodb' | 'libsql'

export type DBStatus = 'provisioning' | 'running' | 'stopped' | 'failed' | 'upgrading'

export interface EngineDefault {
  engine: DBEngine
  image: string
  version: string
  min_memory_mb: number
  default_memory_mb: number
  min_cpu_cores: number
  default_cpu_cores: number
}

export interface DatabaseInstance {
  id: number
  name: string
  server_id?: number
  server_name?: string
  node?: string
  cluster_id?: number
  display_name: string
  engine: DBEngine
  version: string
  /** The storage class the data volume was created on; "default" is the engine's own data root. */
  storage_class?: string
  status: DBStatus
  host: string
  port: number
  admin_user: string
  volume_name?: string
  volume_size_bytes?: number
  // Container limits; 0 = unlimited.
  memory_bytes?: number
  nano_cpus?: number
  // The database size the limits came from; empty for limits set by hand.
  size_class?: string
  mount_path?: string
  size_bytes?: number
  size_synced_at?: string | null
  network_name?: string
  networks?: Network[]
  metadata?: Record<string, string>
  annotations?: Record<string, string>
  upgrade?: UpgradeProgress
  created_at?: string
  updated_at?: string
}

export interface UpgradeProgress {
  from_version: string
  to_version: string
  path: 'in-place' | 'dump-restore'
  phase: string
  error?: string
}

export interface UpgradeOptions {
  current_version: string
  engine: DBEngine
  suggestions: string[]
  affected_app_ids: number[]
}

export interface UpgradePlan {
  from_version: string
  to_version: string
  path: 'in-place' | 'dump-restore'
  major: boolean
  affected_app_ids: number[]
}

export interface LogicalDatabase {
  id: number
  workspace_id: number
  instance_id: number
  name: string
  username: string
  readonly_username?: string
  status: DBStatus
  application_id?: number | null
  env_prefix?: string
  env_map?: Record<string, string>
  env_vars?: string[]
  size_bytes?: number
  size_synced_at?: string | null
  created_at?: string
}

// kind 'instance' is a whole-instance link (Redis): id and name are the instance's.
export interface AppDatabase extends LogicalDatabase {
  kind: 'database' | 'instance'
  instance_name: string
  engine: DBEngine
  host: string
  port: number
}

export interface ConnectionInfo {
  host: string
  port: number
  username: string
  password: string
  database: string
  uri: string
  readonly_username?: string
  readonly_password?: string
  readonly_uri?: string
}

export interface JobEnvVar {
  key: string
  // A secret comes back as the mask; sending the mask back keeps the stored value.
  value: string
  is_secret?: boolean
}

export type JobRunStatus = 'pending' | 'running' | 'succeeded' | 'failed' | 'canceled' | 'skipped'

export interface Job {
  node?: string
  id: number
  workspace_id: number
  application_id: number
  server_id: number
  cronjob_id?: number
  job_definition_id?: number
  wait_deployment_id?: number
  // The deployment a beforeRelease run gated.
  deployment_id?: number
  attempt?: number
  app_name?: string
  name: string
  command: string[]
  entrypoint?: string[]
  image: string
  registry_id?: number
  pull?: boolean
  run_as_user?: string
  env?: JobEnvVar[]
  // false runs without the app's and stack's variables.
  inherit_env?: boolean
  add_capabilities?: string[]
  devices?: string[]
  status: JobRunStatus
  exit_code?: number
  logs?: string
  error?: string
  timeout_secs: number
  source: string
  started_at?: string
  finished_at?: string
  created_at: string
}

export interface CronJob {
  node?: string
  id: number
  workspace_id: number
  application_id: number
  app_name?: string
  uid?: string
  name: string
  display_name?: string
  metadata?: Record<string, string>
  annotations?: Record<string, string>
  schedule: string
  command: string[]
  entrypoint?: string[]
  image?: string
  registry_id?: number
  run_as_user?: string
  env?: JobEnvVar[]
  // false runs without the app's and stack's variables.
  inherit_env?: boolean
  add_capabilities?: string[]
  devices?: string[]
  timeout_secs: number
  enabled: boolean
  concurrency_policy: 'allow' | 'forbid' | 'replace'
  history_limit: number
  last_run_at?: string
  created_at: string
}

// A declared Job (kind: Job), created by apply/GitOps; each run is a Job row.
export interface JobDefinition {
  node?: string
  id: number
  uid?: string
  workspace_id: number
  application_id: number
  app_name?: string
  name: string
  command: string[]
  entrypoint?: string[]
  image?: string
  run_as_user?: string
  env?: JobEnvVar[]
  // false runs without the app's and stack's variables.
  inherit_env?: boolean
  timeout_secs: number
  run_policy: 'onChange' | 'once' | 'onRelease' | 'beforeRelease'
  wait_for_deploy: boolean
  history_limit: number
  backoff_limit: number
  last_job_id?: number
  last_status?: JobRunStatus
  metadata?: Record<string, string>
  created_at: string
  updated_at: string
}

export interface PreReleaseCommand {
  command: string[]
  timeout_secs: number
  backoff_limit: number
}

export interface Secret {
  id: number
  workspace_id: number
  name: string
  display_name?: string
  description?: string
  version: number
  managed?: boolean
  owner_kind?: string
  owner_id?: number
  sealed_key_version?: number
  created_at?: string
  updated_at?: string
}

export interface ForwardSession {
  id: string
  instance_id: number
  workspace_id: number
  host: string
  port: number
  created_at: string
  expires_at: string
}

export interface Volume {
  id: number
  name: string
  server_id?: number
  server_name?: string
  node?: string
  cluster_id?: number
  display_name: string
  docker_name: string
  size_bytes?: number
  // Measured on-disk usage (vs declared size_bytes); absent = never measured.
  used_bytes?: number
  used_measured_at?: string
  // "nfs"/"cifs" are shared rwx for replicated apps across nodes; "host" binds an operator path under /mnt/* on every node.
  driver?: string
  access_mode?: 'rwo' | 'rwx'
  // Bind source for a "host" driver volume (the /mnt/* path); empty otherwise.
  host_path?: string
  // "default" is the built-in class: the Docker engine's own data directory.
  storage_class?: string
  metadata?: Record<string, string>
  annotations?: Record<string, string>
  created_at?: string
}

// Name and path are immutable: volumes and manifests reference the name, and existing data sits under the path.
export interface StorageClass {
  id: number
  name: string
  display_name: string
  description?: string
  server_id: number
  server_name?: string
  cluster_id: number
  path: string
  shared: boolean
  is_default: boolean
  enabled: boolean
  reclaim_policy: 'delete' | 'retain'
  builtin: boolean
  capacity_bytes?: number
  available_bytes?: number
  measured_at?: string
  created_at?: string
  updated_at?: string
}

/** One node's disk under the built-in class: the filesystem holding its Docker data root. */
export interface StorageClassNodeDisk {
  server_id: number
  server_name: string
  is_local: boolean
  capacity_bytes: number
  available_bytes: number
  measured_at?: string
}

/** A volume or database instance whose data lives on a storage class. */
export interface StorageClassUsage {
  kind: 'volume' | 'database'
  id: number
  uid: string
  name: string
  display_name: string
  workspace_id: number
  workspace_name: string
  server_id: number
  server_name?: string
  used_bytes: number
  measured_at?: string
  created_at: string
}

export interface StorageClassDetail extends StorageClass {
  nodes?: StorageClassNodeDisk[]
  usage: StorageClassUsage[]
  used_bytes: number
  volumes: number
  databases: number
}

export interface StorageClassInput {
  name: string
  display_name: string
  description: string
  server_id: number
  path: string
  shared: boolean
  is_default: boolean
  enabled: boolean
  reclaim_policy: 'delete' | 'retain'
}

// Never exposes the operator's host path.
export interface StorageClassOption {
  name: string
  display_name: string
  description?: string
  is_default: boolean
  shared: boolean
}

export interface VolumeUsage {
  app_id: number
  app_name: string
  app_display_name: string
  path: string
}

// WorkspaceStorage is the declared-vs-measured storage summary (GET .../storage).
export interface WorkspaceStorage {
  declared_bytes: number // sum of declared volume sizes
  used_bytes: number // sum of measured on-disk usage
  limit_mb: number // effective plan MaxStorageMB (-1 = unlimited)
  measured_at?: string // oldest measurement across the workspace's volumes
  volume_count: number
}

export interface VolumeDetail extends Volume {
  driver?: string
  exists: boolean
  in_use: boolean
  used_by: VolumeUsage[]
}

export interface VolumeFile {
  path: string
  size: number
  mod_time: number
  is_dir: boolean
}

export interface Backup {
  id: number
  // Per-database, independent of the global id.
  number: number
  engine: DBEngine
  status: 'pending' | 'running' | 'completed' | 'failed'
  trigger: string
  destination: string
  filename?: string
  size_bytes: number
  // Engine version the dump was taken from.
  version?: string
  // Free-text note the operator attached, e.g. "before the v1.3.0 rollout".
  comment?: string
  // Pinned backups are exempt from retention pruning.
  pinned: boolean
  // The passphrase or age recipients are then required to restore it.
  encrypted: boolean
  // sha256 of the stored artifact, as the backup tool reported it.
  sha256?: string
  // The backup tool read the artifact back right after writing it.
  verified_at?: string
  verify_status?: 'ok' | 'failed' | ''
  verify_error?: string
  error?: string
  created_at: string
}

// A recovery point: every database on an instance backed up in one run.
export interface DatabaseBackupSet {
  id: number
  workspace_id: number
  instance_id: number
  // Stable, quotable name: "mbdb_<instance>_<UTC stamp>".
  ref: string
  trigger: string
  status: 'pending' | 'running' | 'completed' | 'failed'
  engine: DBEngine
  version?: string
  // Every artifact in the set is encrypted, so the passphrase is needed to restore.
  encrypted: boolean
  destination: string
  s3_bucket?: string
  s3_path?: string
  size_bytes: number
  error?: string
  started_at?: string | null
  finished_at?: string | null
  created_at: string
  // Absent means never checked.
  verified_at?: string | null
  verify_status?: 'ok' | 'failed'
  verify_error?: string
  // The per-database backups this set is made of.
  items?: Backup[]
}

export interface VerifyResult {
  ref: string
  ok: boolean
  checked: number
  missing?: string[]
  resized?: string[]
  envelope_ok: boolean
  error?: string
}

// The capability comes from the API because reading backup settings needs admin rights a developer may lack.
export interface BackupSetsResponse {
  sets: DatabaseBackupSet[]
  s3_configured: boolean
  // Whether this edition may take a recovery point (Enterprise: recovery_points).
  entitled: boolean
}

// An instance-level schedule: one recovery point per tick, then retention.
export interface DatabaseBackupSetSchedule {
  id: number
  workspace_id: number
  instance_id: number
  cron: string
  enabled: boolean
  // 0 means unbounded. The newest completed set always survives regardless.
  max_sets: number
  retention_days: number
  concurrency: number
  require_encryption?: boolean
  managed_by?: string
  last_run_at?: string | null
  created_at: string
}

// May or may not be one this workspace has a record of.
export interface DiscoveredSet {
  ref: string
  instance: string
  engine: DBEngine
  version?: string
  created_at: string
  size_bytes: number
  encrypted: boolean
  prefix: string
  artifacts: {
    database: string
    filename: string
    size_bytes?: number
    encrypted: boolean
    // Whether the object is actually still in the bucket.
    present: boolean
  }[]
  // Already in this workspace's own history.
  known: boolean
  set_id?: number
  // The workspace's passphrase opens it and every artifact is present.
  openable: boolean
  reason?: string
}

// What adopting a discovered recovery point produced.
export interface AdoptResult {
  ref: string
  set_id: number
  adopted: number
  already_known: boolean
  // They stay in the bucket; recreate the database and adopt again to pick them up.
  skipped?: { database: string; filename: string; reason: string }[]
}

// A restore runs after its request; this is its record.
export interface Restore {
  id: number
  kind: 'database' | 'recovery_point' | 'volume'
  instance_id?: number
  database_id?: number
  volume_id?: number
  source: string
  status: 'pending' | 'running' | 'completed' | 'failed'
  error?: string
  restored?: string[]
  failed?: string[]
  started_at?: string
  finished_at?: string
}

export interface SetRestoreResult {
  ref: string
  restored: string[]
  failed?: string[]
}

export interface BackupSchedule {
  id: number
  cron: string
  destination: string
  enabled: boolean
  max_backups?: number
  retention_days?: number
  managed_by?: string
  last_run_at?: string | null
}

export interface VolumeBackup {
  id: number
  volume_id: number
  server_id: number
  volume_name: string
  status: 'pending' | 'running' | 'completed' | 'failed'
  trigger: string
  s3_bucket?: string
  s3_path?: string
  filename?: string
  size_bytes: number
  error?: string
  started_at?: string | null
  finished_at?: string | null
  created_at: string
  // Recovery point fields (Enterprise). A backup without a ref is a plain archive.
  ref?: string
  schedule_id?: number | null
  consistency?: string
  encrypted: boolean
  pinned: boolean
  verified_at?: string | null
  verify_status?: 'ok' | 'failed' | ''
  verify_error?: string
}

export interface VolumeBackupStatus {
  s3_configured: boolean
  entitled: boolean
  mutable: boolean
  sealing: boolean
}

export interface VolumeBackupSchedule {
  id: number
  volume_id: number
  cron: string
  enabled: boolean
  max_points: number
  retention_days: number
  last_run_at?: string | null
  created_at: string
}


export interface MetricSample {
  recorded_at: string
  cpu_percent: number
  memory_bytes: number
  memory_percent: number
  net_rx_bytes: number
  net_tx_bytes: number
}

// ProcessList is the running processes in a container (the "docker top" view).
export interface ProcessList {
  titles: string[]
  processes: string[][]
}

// StatsSample is the live container stats snapshot (GET .../metrics).
export interface StatsSample {
  cpu_percent: number
  memory_usage_bytes: number
  memory_limit_bytes: number
  memory_percent: number
  network_rx_bytes: number
  network_tx_bytes: number
  containers?: number // set on the total of a replicated app
}

export interface ApiKey {
  id: number
  name: string
  key_prefix: string
  scopes: string[]
  allowed_ips: string[] | null
  last_used_at: string | null
  expires_at: string | null
  revoked: boolean
  created_at: string
  // null = account-wide (all the user's workspaces); set = scoped to one workspace.
  workspace_id?: number | null
}

export interface ApiKeyCreated {
  id: number
  name: string
  key: string
  key_prefix: string
  scopes: string[]
  allowed_ips: string[] | null
  expires_at: string | null
  message: string
  // Set for a workspace-scoped key; absent for account-wide.
  workspace_id?: number | null
}

export interface CreateApiKeyInput {
  name: string
  scopes?: string[]
  allowed_ips?: string[]
  expires_in_days?: number
  // Omit / null for an account-wide key; set to scope the key to one workspace.
  workspace_id?: number | null
}

export interface CreateServiceAccountKeyInput {
  name: string
  scopes: string[]
  allowed_ips?: string[]
  expires_in_days?: number
}

export interface Member {
  id: number
  workspace_id: number
  user_id: number
  role: 'owner' | 'admin' | 'developer' | 'viewer'
  custom_role_id?: number | null
  /** The SSO provider whose groups granted this membership; empty when added by hand. */
  managed_by?: string
  user: User
}

export interface Invitation {
  id: number
  email: string
  role: string
  status: string
  created_at: string
}

export interface PendingInvitation {
  id: number
  workspace_id: number
  workspace_name: string
  role: string
  invited_by_name: string
  expires_at: string
  created_at: string
}

// AuditActor is who performed an audited action; kind 'service' marks a service account.
export interface AuditActor {
  id: number
  name: string
  email: string
  kind: 'user' | 'service'
}

export interface AuditLog {
  id: number
  actor_id?: number
  actor?: AuditActor
  action: string
  target_type: string
  target_id: string
  ip_address: string
  created_at: string
}

export interface AuditLogDetail extends AuditLog {
  workspace_id?: number | null
  metadata?: Record<string, unknown>
  actor_name?: string
  actor_email?: string
  actor_kind?: 'user' | 'service'
}

export type ServerConnectivity = 'edge-gateway' | 'cluster'

export type ServerRole = 'manager' | 'node'

/** `unsupported` is decided locally (works offline); `outdated` needs the release check; absent is unknown, no badge. */
export type AgentState = 'current' | 'outdated' | 'unsupported'

export interface Server {
  id: number
  /** Stable for the node's life: /api/v1/provider/{name} is built from it. */
  name: string
  /** Free-text label shown in the UI; not unique. */
  display_name?: string
  cluster_id?: number
  role?: ServerRole
  connectivity?: ServerConnectivity
  access_mode?: 'socket' | 'agent' | 'api'
  docker_endpoint: string
  tls_enabled?: boolean
  is_local: boolean
  status: 'online' | 'offline' | 'unknown'
  last_seen_at?: string | null
  address?: string
  agent_connected?: boolean
  agent_version?: string
  /** Computed per request, never stored, since node build and newest release move independently; absent means unknown. */
  agent_state?: AgentState
  /** The version to upgrade to; set only when this node is behind it. */
  agent_latest_version?: string
  agent_update_security?: boolean
  /** The node's CLUSTER belongs to one organization, so the node does too. A node holds none itself. */
  dedicated?: boolean
  organization_name?: string
  /** The cluster the dedication comes from; set alongside it. */
  cluster_name?: string
  engine_version?: string
  cordoned?: boolean
  // False keeps new app replicas off the node; draining moves the ones it has.
  schedulable?: boolean
  draining?: boolean
  labels?: Record<string, string>
  gateway_deployed_at?: string | null
  /** Filesystem holding Docker's data root, from the node capacity sweep; 0 until measured. */
  storage_bytes?: number
  storage_free_bytes?: number
  capacity_measured_at?: string | null
  // Populated only when cluster mode is on; otherwise the node is shown as standalone.
  swarm_node_id?: string
  // The global agent service landed on a swarm member and the agent registered itself, rather than an admin adding it.
  auto_joined?: boolean
  swarm_role?: SwarmRole
  swarm_availability?: 'active' | 'pause' | 'drain'
  swarm_state?: 'ready' | 'down' | 'unknown' | 'disconnected'
  in_swarm?: boolean
  /** An admin chose to run a gateway on this swarm member besides its location's gateway node. */
  additional_gateway?: boolean
  created_at?: string
  updated_at?: string
}

// "standalone" means cluster mode is on but the node is not a swarm member.
export type SwarmRole = 'leader' | 'manager' | 'worker' | 'standalone'

export type ClusterMode = 'standalone' | 'swarm'

/** One DNS record pointing a host at a public address. */
export interface AddressRecord {
  type: 'A' | 'AAAA' | 'CNAME'
  name: string
  value: string
}

// Tenants see a cluster as a location.
/** Who may place into a cluster: everyone, platform admins only, or one organization. */
export type ClusterVisibility = 'all' | 'restricted' | 'organization'

export interface Cluster {
  id: number
  uid: string
  name: string
  display_name?: string
  location_code?: string
  mode: ClusterMode
  is_default: boolean
  manager_server_id: number
  ingress_server_id: number
  /** Public IPv4 address DNS records point at (A records). */
  ingress_ip?: string
  /** Public IPv6 address DNS records point at (AAAA records). */
  ingress_ipv6?: string
  /** CNAME target, used only when the cluster has no IP. */
  ingress_hostname?: string
  visibility: ClusterVisibility
  // Set together with visibility "organization": the tenant this location is dedicated to.
  organization_id?: number | null
  /** Derived from organization_id; not even a platform admin can place outside it, unlike `restricted` visibility. */
  dedicated?: boolean
  organization_name?: string
  cordoned: boolean
  legacy_ingress: boolean
  external_base_domain?: string
  external_cert_provider?: string
  /** A system-workspace certificate serving every generated URL here; absent means one certificate per app. */
  external_certificate_id?: number
  external_certificate?: ExternalCertificateInfo
  external_domain_pinned?: boolean
  external_provider_pinned?: boolean
  external_apps?: number
  service_endpoint_mode?: 'vip' | 'dnsrr'
  node_count: number
  // Summed from the cluster's nodes; absent until at least one has been measured.
  capacity?: ClusterCapacity | null
  created_at?: string
  updated_at?: string
}

// ClusterStatus is the manager's swarm capability + state.
export interface ClusterStatus {
  enabled: boolean
  // Swarm's id is unreadable and its manager address moves, so this is the only human name.
  name?: string
  local_node_state: string
  manager_addr?: string
  node_id?: string
  managers: number
  nodes: number
  // Set only in cluster mode; a self-run proxy attaches via docker network connect <ingress_network> <proxy>.
  ingress_network?: string
  // Non-zero means cross-node traffic fails for those workspaces; conversion only runs on enable, so upgrades need it applied.
  networks_pending?: number
  // All-or-nothing: Swarm carries the agent to every worker, so this says whether workers are managed at all.
  agents_deployed?: boolean
  agent_tasks?: number
  // Surfaced so a skip-verify setting made once for a self-signed cert cannot quietly become permanent.
  agent_insecure_tls?: boolean
  // The healthy state for a private control plane: verification still happens, anchored on their CA.
  agent_custom_ca?: boolean
  // A host-file dependency, so the CA must exist on every node including future ones.
  agent_ca_cert_path?: string
  error?: string
  // Podman has no Swarm; absent until the manager node was read.
  engine?: 'docker' | 'podman'
}

export interface ClusterJoinInstructions {
  worker_token: string
  manager_addr: string
  command: string
}

// Docker inside a VM (Desktop, OrbStack) forms a swarm but cross-node traffic times out: VXLAN/IPSec can't reach it.
export interface ClusterFinding {
  severity: 'blocker' | 'warning' | 'info'
  title: string
  detail: string
}
export interface ClusterFirewallRule {
  port: string
  purpose: string
}
export interface ClusterPreflight {
  engine_os: string
  // Single-node cluster mode still works.
  multi_node_capable: boolean
  findings: ClusterFinding[]
  firewall: ClusterFirewallRule[]
}

// Separates unresolvable names, connections that never complete, and payloads silently dropped at the MTU.
export interface NetCheckProbe {
  server_id: number
  node_name: string
  reachable: boolean
  error?: string
}
export interface NetCheckResult {
  from: string
  to: string
  dns: boolean
  tcp: boolean
  payload: boolean // a 1400-byte body round-tripped
  ip?: string
  error?: string
  verdict: string
}
export interface NetCheck {
  network: string
  probes: NetCheckProbe[]
  results: NetCheckResult[]
  // A service virtual IP dialed on the node its task runs on.
  vip?: NetCheckResult
  ok: boolean
  summary: string
}

// Only the manager can enumerate these; Miabi may have no client for the node holding the container.
export interface SwarmTask {
  id: string
  service_name: string
  node_id: string
  image?: string
  slot?: number
  state: string
  desired_state: string
  message?: string
  error?: string
  updated_at?: string
}

// Offered so agents can be pinned to it instead of skipping verification.
export interface ControlPlaneCert {
  pem: string
  subject: string
  issuer: string
  not_after: string
  fingerprint: string
  self_signed: boolean
  // Already verifies against the system pool: no CA needs distributing at all.
  publicly_trusted: boolean
  // The names the certificate actually vouches for (its SANs). Empty means none.
  hosts?: string[]
  // Trusting a CA does not skip the hostname check, so a cert with no SANs (Goma's default) still fails.
  matches_host: boolean
  dial_host: string
  // Pinning a leaf works until renewal, when every agent drops at once; then paste the actual CA.
  anchor_is_ca: boolean
}

export interface ClusterMember {
  id: string
  hostname: string
  role: string // manager | worker
  availability: string // active | pause | drain
  state: string // ready | down | unknown | disconnected
  leader: boolean
  reachability?: string
  addr?: string
  engine_version?: string
  // Reported over the swarm control plane, so it is known even for an unmanaged member with no agent.
  nano_cpus?: number // 1e9 == one core
  memory_bytes?: number // total, not used
  os?: string
  arch?: string
  // How many service tasks the scheduler currently runs on this node.
  tasks: number
  managed: boolean
  server_id?: number
  server_name?: string
  is_manager: boolean
}

export interface DockerInfo {
  // Absent when the engine could not be read.
  engine?: 'docker' | 'podman'
  version: string
  os: string
  arch: string
  containers: number
  containers_running: number
  images: number
  cpus: number
  mem_total: number
}

export interface NodeStats extends DockerInfo {
  volumes: number
  networks: number
  // Miabi's own runtime container on this node (manager or agent), if known.
  self_container?: { id: string; name: string }
}

export interface ContainerStat extends StatsSample {
  id: string
}

// Local node reads procfs; remote nodes push via agent, or are sampled by a short-lived container (up to a minute old).
export interface NodeHostMetrics {
  available: boolean
  reason?: string
  source?: 'local' | 'agent' | 'sampled'
  // Deprecated: true for any remote reading; read `source`.
  sampled?: boolean
  age_seconds?: number
  load1?: number
  uptime_s?: number
  // /proc is not cgroup-aware, so a containerised or memory-limited node reports its host.
  physical_host?: boolean
  cpu_percent: number
  mem_total_bytes: number
  mem_used_bytes: number
  mem_percent: number
}

export interface ContainerPort {
  private_port: number
  public_port?: number
  protocol: string
}

export interface Container {
  id: string
  names: string[]
  image: string
  state: string
  status: string
  health?: string
  created?: number
  started_at?: string
  ports?: ContainerPort[]
  labels?: Record<string, string>
}

export interface DockerVolume {
  name: string
  driver: string
  mountpoint?: string
  labels?: Record<string, string>
}

export interface DockerNetwork {
  id: string
  name: string
  driver: string
  scope: string
  labels?: Record<string, string>
}

export interface GatewayStatus {
  connectivity: string
  deployed: boolean
  running: boolean
  imported?: boolean
  container?: string
  image?: string
  image_effective?: string
  image_override?: string
  health?: string
  status?: string
  // redis_shared means the gateway reuses the platform Redis rather than a per-node one.
  redis_enabled?: boolean
  redis_shared?: boolean
  /** Middleware rules and inline TLS are encrypted rather than served in the clear. */
  config_encrypted?: boolean
  /** Which key: 'node' = this node's own, 'cluster' = shared by the cluster's gateways, 'shared' = the central passphrase. */
  config_key_scope?: 'node' | 'cluster' | 'shared'
  /** Cluster whose provider endpoint the gateway polls; absent means the node's own endpoint. */
  provider_cluster?: string
  /** Set when a customised config still polls the node endpoint although the node serves this cluster. */
  legacy_provider_cluster?: string
  // In-flight safe-update progress, if any.
  update?: GatewayUpdateProgress
}

export interface GatewayUpdateProgress {
  from_image: string
  to_image: string
  // queued | pulling | testing | observing | promoting | verifying | done | failed
  phase: string
  error?: string
}

export interface GatewayCandidate {
  id: string
  name: string
  image: string
  state: string
}

// --- GitOps & CI/CD ---

export type GitSyncPolicy = 'manual' | 'auto'
export type GitSourceStatus = 'unknown' | 'synced' | 'out_of_sync' | 'progressing' | 'error' | 'degraded'

export interface GitSource {
  id: number
  workspace_id: number
  name: string
  display_name?: string
  repo_url: string
  ref: string
  path: string
  git_repository_id?: number | null
  sync_policy: GitSyncPolicy
  prune: boolean
  self_heal: boolean
  allow_empty: boolean
  require_sealed_secrets: boolean
  // What deleting the project does to its resources: orphan keeps them, cascade removes them.
  delete_policy?: 'orphan' | 'cascade'
  // "gitops" for a project another declares (id in miabi.io/gitops-source); "apply" for one made by miabi apply.
  metadata?: Record<string, string>
  status: GitSourceStatus
  message?: string
  // The last reconcile that actually CHANGED something — not the last poll.
  last_synced_commit?: string
  last_synced_author?: string
  last_synced_subject?: string
  last_synced_at?: string | null
  // Every reconcile attempt, changed or not, succeeded or failed.
  last_checked_commit?: string
  last_checked_at?: string | null
  created_at: string
  updated_at: string
}

export type PlanAction = 'create' | 'update' | 'delete' | 'noop'

export interface PlanFieldDiff {
  field: string
  from: string
  to: string
}

export interface PlanChange {
  action: PlanAction
  kind: string
  name: string
  reason?: string
  fields?: PlanFieldDiff[]
}

export interface ApplyPlan {
  changes: PlanChange[] | null
}

// teardown is present only for a cascade delete.
export interface GitOpsDeleteResult {
  message: string
  teardown?: ApplyResult | null
}

// Resource topology graph for a GitOps project (project-detail view).
export type NodeStatus = 'synced' | 'out_of_sync' | 'missing' | 'orphaned'
export type EdgeType = 'mount' | 'stack' | 'route' | 'domain' | 'database' | 'secret' | 'app-ref' | 'schedule' | 'run'

export interface TopologyNode {
  key: string // "<Kind>/<name>" — matches edge endpoints
  kind: string // Application, Database, Volume, Route, Stack, Secret, Domain
  name: string
  status: NodeStatus
  live_id?: number // 0/absent when not yet created
  slug?: string
  health?: string // kind-specific runtime status (e.g. an app's "running")
  url?: string // public address (e.g. a route's host) when the resource has one
}

export interface TopologyEdge {
  from: string
  to: string
  type: EdgeType
}

export interface Topology {
  nodes: TopologyNode[] | null
  edges: TopologyEdge[] | null
  counts: Partial<Record<NodeStatus, number>>
  // Nodes/edges then reflect the last deployed state and `live` is true.
  error?: string
  live?: boolean
}

export interface ApplyFailure {
  kind: string
  name: string
  action: string
  error: string
}

export interface ApplyResult {
  plan: ApplyPlan
  applied: number
  dry_run: boolean
  failures?: ApplyFailure[]
  workspace_id: number
}

export type PipelineRunStatus = 'pending' | 'running' | 'succeeded' | 'failed' | 'canceled'

export interface PipelineRunSummary {
  id: number
  number: number
  status: PipelineRunStatus
  trigger?: string
  commit?: string
  /** The version tag the run builds, e.g. v1.4.2; absent without a version policy. */
  image_tag?: string
  started_at?: string | null
  finished_at?: string | null
  created_at: string
}

/** Who owns a pipeline's spec: authored in Miabi, or mirrored from a repo file. */
export type PipelineSource = 'manual' | 'repo'

export interface PipelineDefinition {
  id: number
  workspace_id: number
  name: string
  display_name?: string
  application_id?: number | null
  /** The reference format and what to send back on update; present only on a repository-bound pipeline. */
  git_repository?: string
  /** The bound application's name, filled on read. */
  application_name?: string
  /** Read-only: write `git_repository`. */
  git_repository_id?: number | null
  /** Empty clones the repository's default branch. */
  branch?: string
  spec: string
  enabled: boolean
  /** Absent on pipelines created before repository adoption existed — treat as 'manual'. */
  source?: PipelineSource
  /** Repo-relative path the spec is read from, e.g. '.miabi/pipeline.yaml'. */
  source_path?: string
  /** Branch the spec is read from. */
  source_ref?: string
  /** Commit the stored spec was last read at. */
  source_commit?: string
  created_at: string
  updated_at: string
  last_run?: PipelineRunSummary | null
}

export interface PipelineStepRun {
  id: number
  pipeline_run_id: number
  ordinal: number
  name: string
  status: PipelineRunStatus
  image?: string
  uses?: string
  exit_code: number
  // continue_on_error: a failure here doesn't fail the run (the step still shows failed).
  continue_on_error?: boolean
  // no_cache: this build step rebuilt every layer instead of reusing cached ones.
  no_cache?: boolean
  // platforms: the platforms this build step's image was built for; absent means the runner's own.
  platforms?: string[]
  logs?: string
  started_at?: string | null
  finished_at?: string | null
  created_at: string
}

// Full stored per-step logs of a finished pipeline run (load-once, JSON).
export interface PipelineStepLogHistory {
  ordinal: number
  name: string
  status: string
  lines: string[]
  truncated: boolean
}
export interface PipelineRunLogHistory {
  status: string
  steps: PipelineStepLogHistory[]
}

export interface PipelineRun {
  id: number
  workspace_id: number
  pipeline_id: number
  number: number
  status: PipelineRunStatus
  trigger: string
  branch?: string
  commit?: string
  commit_message?: string
  image_id?: number | null
  /** The version reserved for this run (1.4.2) and the tag it renders to (v1.4.2). */
  version?: string
  image_tag?: string
  error?: string
  // no_cache: the run was asked to ignore the build cache (a one-off override of the spec).
  no_cache?: boolean
  started_at?: string | null
  finished_at?: string | null
  created_at: string
  steps?: PipelineStepRun[]
  /** The deployment this run's deploy step created; filled on the run detail read. */
  deployment?: RunDeployment
}

export interface RunDeployment {
  id: number
  number: number
  status: DeploymentStatus
  application_id: number
  application_name?: string
}

// --- Versioning ---

export type VersionScheme = 'semver' | 'calver' | 'run'
export type VersionBump = 'patch' | 'minor' | 'major'
export type OtherBranches = 'prerelease' | 'run-tag'

/** How an image repository numbers its builds, as the API and a pipeline's `versioning:` block write it. */
export interface VersionSettings {
  scheme: VersionScheme
  template?: string
  series?: string
  bump?: VersionBump
  start?: string
  calver_format?: string
  branches: { release?: string[]; others?: OtherBranches; series?: Record<string, string> }
  floating_tags?: string[]
  bump_from_commits?: boolean
}

export interface VersionPolicy {
  id: number
  uid: string
  workspace_id: number
  application_id?: number | null
  pipeline_id?: number | null
  scheme: VersionScheme
  template: string
  series?: string
  bump: VersionBump
  start?: string
  calver_format?: string
  release_branches?: string[]
  other_branches: OtherBranches
  branch_series?: Record<string, string>
  floating_tags?: string[]
  bump_from_commits: boolean
  /** The pipeline whose `versioning:` block owns these settings; empty when the API owns them. */
  managed_by?: string
  current?: string
  owner_kind?: 'application' | 'pipeline'
  repository?: string
  /** The tag the next release build gets. */
  next?: string
  created_at: string
  updated_at: string
}

export type VersionAllocationStatus = 'reserved' | 'published' | 'abandoned'

export interface VersionAllocation {
  id: number
  policy_id: number
  version: string
  tag: string
  series?: string
  branch?: string
  prerelease: boolean
  bump?: VersionBump
  exact?: boolean
  status: VersionAllocationStatus
  pipeline_run_id: number
  run_number?: number
  pipeline_id?: number
  digest?: string
  note?: string
  created_at: string
}

/** One upcoming version, as a preview lists it. */
export interface VersionPlan {
  version: string
  tag: string
  series?: string
  branch?: string
  prerelease: boolean
  bump?: VersionBump
  note?: string
}

// --- Built-image catalog ---

export interface Image {
  id: number
  workspace_id: number
  repository: string
  digest: string
  tag?: string
  size_bytes: number
  pipeline_run_id?: number | null
  application_id?: number | null
  commit?: string
  runner?: string
  built_at?: string | null
  created_at: string
}

// --- Environments & Releases ---

export interface Environment {
  id: number
  workspace_id: number
  name: string
  display_name?: string
  description?: string
  rank: number
  required_approvals: number
  git_source_id?: number | null
  created_at: string
  updated_at: string
}

export interface WorkspaceRelease {
  id: number
  application_id: number
  application_name: string
  application_display_name: string
  version: number
  image: string
  image_tag?: string
  digest?: string
  commit?: string
  active: boolean
  pinned: boolean
  environment_id?: number | null
  created_at: string
}

export interface ReleaseApproval {
  id: number
  workspace_id: number
  release_id: number
  environment_id?: number | null
  approver_id: number
  approved: boolean
  comment?: string
  created_at: string
}

export interface EnvApproval {
  environment_id: number
  environment_name: string
  required_approvals: number
  approvals: number
  satisfied: boolean
}

export interface ReleaseApprovalStatus {
  environments: EnvApproval[] | null
  approvals: ReleaseApproval[] | null
}

// --- RBAC: permissions, custom roles, per-resource policies ---

export interface PermissionInfo {
  id: string
  resource: string
  action: string
}
export interface RolePreset {
  role: string
  permissions: string[]
}
export interface PermissionCatalog {
  permissions: PermissionInfo[]
  roles: RolePreset[]
}

export interface CustomRole {
  id: number
  workspace_id: number | null
  name: string
  base_role: WorkspaceRole
  permissions: string[]
  created_at?: string
  updated_at?: string
}

export interface ResourcePolicy {
  id: number
  workspace_id: number
  user_id: number
  resource_type: string
  resource_id: number
  permissions: string[]
  user?: User
}

// --- Commercial license (Enterprise) ---

export type LicenseEdition = 'community' | 'enterprise'
export type LicenseState = 'valid' | 'grace' | 'degraded' | 'none' | 'binding_mismatch' | 'unknown_signing_key'

export interface LicenseEntitlements {
  edition: LicenseEdition
  tier?: string // commercial plan label (professional | business | enterprise)
  install_id?: string // Install ID the license is bound to (empty = not bound)
  url?: string // deployment URL the license is bound to (empty = not bound)
  console?: string // Miabi Console host the license is bound to (empty = not bound)
  // console_pending keeps the state valid: only billing is granted until the install enrols to that console.
  binding_error?: 'install_id' | 'url' | 'console' | 'console_pending'
  signing_key?: string // the untrusted key id, when state is unknown_signing_key
  state: LicenseState
  customer?: string
  license_id?: string
  flags: Record<string, boolean>
  limits: Record<string, number>
  not_after?: string | null
  grace_ends?: string | null
  degraded_reason?: 'node_allowance'
}

// UserEntitlements is the license subset any signed-in user can read: enough to gate EE features.
export interface UserEntitlements {
  edition: LicenseEdition
  tier?: string
  state: LicenseState
  flags: Record<string, boolean>
}

// LicensePlanUsage reports the plan-catalog size against the edition cap.
export interface LicensePlanUsage {
  used: number
  limit: number // -1 = unlimited
}

// LicenseNodeAllowance is a soft allowance: going over warns, and 30 days over makes licensed features read-only.
export interface LicenseNodeAllowance {
  used: number
  limit: number // -1 = the license sets no allowance
  over_since?: string | null
  read_only_from?: string | null
}

export interface LicenseView extends LicenseEntitlements {
  instance_install_id: string // THIS deployment's Install ID ("Your Install ID")
  plan_usage: LicensePlanUsage
  node_allowance: LicenseNodeAllowance
  warnings: string[]
}

export interface LicenseHealth {
  edition: LicenseEdition
  state: LicenseState
  node_allowance: LicenseNodeAllowance
  warnings: string[]
}

// --- Domains (owned hostnames) ---

export type DomainTLSMode = 'acme' | 'custom'

export type VerifiedVia = 'dns' | 'dns_provider' | 'admin'

export interface Domain {
  id: number
  workspace_id: number
  name: string
  tls_mode: DomainTLSMode
  wildcard: boolean
  verified: boolean
  verified_at?: string | null
  verification_token: string
  // "admin" is a waiver, not a proof: the drift cron never un-verifies it.
  verified_via?: VerifiedVia
  // Last ownership check (whether it passed or failed) and the last failure reason.
  verification_checked_at?: string | null
  verification_error?: string
  // Its routes are forced offline and it cannot be verified.
  banned?: boolean
  banned_at?: string | null
  ban_reason?: string
  challenge_host: string
  challenge_value: string
  dns_provider_id?: number | null
  automated?: boolean
  // Served by every route under the domain that sets no TLS of its own.
  certificate_id?: number | null
  certificate_name?: string
  // Served despite no ownership proof because the workspace is privileged; computed per request, never stored.
  serving_unverified?: boolean
  created_at: string
  updated_at: string
}

// --- Admin: platform-wide domains ---

export type DomainStatus = 'pending' | 'verified' | 'failed' | 'banned'

export interface AdminDomain {
  id: number
  workspace_id: number
  workspace_name: string
  name: string
  status: DomainStatus
  verified: boolean
  verified_at?: string | null
  tls_mode: DomainTLSMode
  wildcard: boolean
  automated: boolean
  created_at: string
}

// RouteSyncStatus is a route's config-sync status with the gateway.
export type RouteSyncStatus = 'pending' | 'live' | 'offline' | 'error'

export interface AdminRoute {
  id: number
  workspace_id: number
  workspace_name: string
  application_id: number
  app_name: string
  name: string
  path: string
  hosts?: string[]
  tls_mode: string
  enabled: boolean
  generated: boolean
  status: RouteSyncStatus
  status_reason?: string
  synced_at?: string | null
  created_at: string
}

// ResyncSummary reports the outcome of a platform-wide route resync.
export interface ResyncSummary {
  workspaces: number
  failed: number
  routes: number
  live: number
  offline: number
  errors: number
  pending: number
  failed_list?: { workspace_id: number; name: string; error: string }[]
}

export interface AdminDomainRoute {
  id: number
  name: string
  hosts: string[]
  status: RouteStatus
  status_reason?: string
  enabled: boolean
}

// DomainRoute is a route served under a domain, shown on the domain detail page.
export interface DomainRoute {
  id: number
  name: string
  hosts: string[]
  status: RouteStatus
  status_reason?: string
  enabled: boolean
}

export interface DomainDetail extends Domain {
  routes: DomainRoute[]
}

export interface AdminDomainDetail extends Domain {
  workspace_name: string
  workspace_privileged: boolean
  routes: AdminDomainRoute[]
  recent_events: AdminEvent[]
}

export interface PipelineRunEvent {
  run_id: number
  pipeline_id: number
  number: number
  status: PipelineRunStatus
  started_at?: string
  finished_at?: string
}

export type SearchKind =
  | 'application'
  | 'stack'
  | 'database'
  | 'volume'
  | 'network'
  | 'domain'
  | 'route'
  | 'certificate'
  | 'secret'
  | 'config'
  | 'pipeline'
  | 'gitsource'
  | 'environment'
  | 'registry'
  | 'gitrepository'

export interface SearchResult {
  kind: SearchKind
  id: number
  uid?: string
  name: string
  display_name?: string
  detail?: string
}

export interface SearchResponse {
  query: string
  kind?: string
  results: SearchResult[]
  kinds: string[]
}

// Controls fixed at boot from the environment.
export interface GeoIPStatus {
  country_data: boolean
  /** Absent when the gateway is too old to report it or has no database. */
  database?: { type: string; built_at: number }
  credit: 'required' | 'not_required' | 'unknown'
  suggested?: { origin: string; url?: string }
}

export interface AuthAccessStatus {
  registration_enabled: boolean
  password_reset_enabled: boolean
  // Why a switched-on sign-up still cannot be offered; empty when it can.
  blocked?: string
}

// reserved means approved but not on the node until redeploy; unmanaged means a container holds it with no binding.
export type PortEntryState = 'pending' | 'reserved' | 'published' | 'unmanaged'

export interface PortEntry {
  host_port: number
  protocol: string
  state: PortEntryState
  binding_id?: number
  workspace_id?: number
  application_id?: number
  app_name?: string
  container_port?: number
  container?: string
  requested_by?: number
  created_at?: string
}

export interface PortNodeOverview {
  server_id: number
  name: string
  // False when the node was unreachable: entries come from the binding table alone, saying nothing about unmanaged ports.
  inspected: boolean
  entries: PortEntry[]
}

export interface PortOverview {
  min_port: number
  max_port: number
  nodes: PortNodeOverview[]
}

// 0 = common (any privileged workspace), 1 = elevated (the system workspace).
export type CapabilityTier = 0 | 1

export interface Capability {
  name: string
  tier: CapabilityTier
  help: string
}

export interface DeviceCatalogEntry {
  path: string
  /** True when the path is the whole device; false when it is a prefix (/dev/ttyUSB → /dev/ttyUSB0). */
  exact: boolean
  tier: CapabilityTier
  help: string
}

export interface CapabilityCatalog {
  /** False means the lists are empty because nothing may be granted. */
  enabled: boolean
  capabilities: Capability[]
  devices: DeviceCatalogEntry[]
  max_capabilities: number
  max_devices: number
}

export interface GrantedApp {
  application_id: number
  application_name: string
  workspace_id: number
  workspace_name: string
  elevated: boolean
  add_capabilities?: string[]
  devices?: string[]
}

export interface ElevationState {
  required: boolean
  active: boolean
  has_two_factor: boolean
  ip_allowed: boolean
  expires_at?: string
  idle_expires_at?: string
  locked_until?: string
  ttl_seconds: number
  idle_seconds: number
}

/** The certificate serving a cluster's generated URLs. Unusable means the gateway falls back to one per app. */
export interface ExternalCertificateInfo {
  name: string
  dns_names: string[]
  not_after: string
  usable: boolean
  problem?: string
}

/** A system-workspace certificate offered for a cluster's generated URLs; problem says why it can't serve them. */
export interface ExternalCertificateOption {
  id: number
  name: string
  display_name?: string
  dns_names: string[]
  source: string
  status: string
  not_after: string
  problem?: string
}

export type BillingAPIState = 'off' | 'unlicensed' | 'on'

export interface AdminInfo {
  billing_api: BillingAPIState
  migration_enabled: boolean
}

export interface BillingConnection {
  connected: boolean
  console_url?: string
  console_instance_id?: string
  notify_url?: string
  portal_allowed_hosts?: string[]
  key_prefix?: string
  key_last_used_at?: string
  connected_at?: string
  connected_by?: number
  /** MIABI_BILLING_CONNECTION_LOCKED: once connected, the connection cannot be removed here. */
  locked: boolean
}

export interface AdminBillingStatus {
  billing_api: BillingAPIState
  connection: BillingConnection
}
