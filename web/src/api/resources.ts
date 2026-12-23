import api, { sseUrl } from './client'
import type {
  ApiResponse, DatabaseInstance, DatabaseSizeOffer, DBLiveStatus, LogicalDatabase, ConnectionInfo, ForwardSession, DBEngine, EngineDefault, UpgradeOptions, UpgradePlan,
  Volume, VolumeDetail, VolumeFile, VolumeBackup, VolumeBackupStatus, VolumeBackupSchedule, WorkspaceStorage, StorageClassOption, Backup, BackupSchedule, DatabaseBackupSet, DatabaseBackupSetSchedule, BackupSetsResponse, DiscoveredSet, AdoptResult, Restore, VerifyResult, AccentCode, AccentPolicy, MetricSample, StatsSample, ApiKey, ApiKeyCreated, CreateApiKeyInput, CreateServiceAccountKeyInput, User,
  Member, Invitation, AuditLog, AuditLogDetail, RecentEvent, PageableResponse, Job, CronJob, JobDefinition, JobEnvVar, PreReleaseCommand, WorkspaceUsage, WorkspaceLiveSample, WorkspaceHistoryPoint,
  SecurityStatus, SecurityOverview, SecurityPolicy, SavePolicyInput, SecurityEvent, ApprovedBinding,
} from './types'

const w = (ws: number) => `/workspaces/${ws}`

// Create/update payload for a CronJob (targets an app via application_id).
export interface CronJobInput {
  application_id?: number
  // Slugified into the workspace-unique name; blank generates one.
  name?: string
  display_name?: string
  schedule: string
  command: string[]
  entrypoint?: string[]
  image?: string
  registry_id?: number | null
  // Account like "1000", "1000:1000" or "node"; blank inherits the app's when each run fires.
  run_as_user?: string
  timeout_secs?: number
  enabled?: boolean
  concurrency_policy?: 'allow' | 'forbid' | 'replace'
  history_limit?: number
  env?: JobEnvVar[]
  inherit_env?: boolean
}

// Each job targets an application but is managed at the workspace level.
export const jobApi = {
  list: (ws: number, filter: { appId?: number; status?: string; source?: string } = {}) =>
    api.get<ApiResponse<Job[]>>(`${w(ws)}/jobs`, {
      params: { app_id: filter.appId || undefined, status: filter.status || undefined, source: filter.source || undefined },
    }),
  run: (ws: number, body: { application_id: number; name?: string; command: string[]; entrypoint?: string[]; image?: string; registry_id?: number | null; run_as_user?: string; timeout_secs?: number; env?: JobEnvVar[]; inherit_env?: boolean }) =>
    api.post<ApiResponse<Job>>(`${w(ws)}/jobs`, body),
  get: (ws: number, jobId: number) => api.get<ApiResponse<Job>>(`${w(ws)}/jobs/${jobId}`),
  cancel: (ws: number, jobId: number) => api.post<ApiResponse<{ message: string }>>(`${w(ws)}/jobs/${jobId}/cancel`),
  remove: (ws: number, jobId: number) => api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/jobs/${jobId}`),

  cronJobs: (ws: number, appId?: number) =>
    api.get<ApiResponse<CronJob[]>>(`${w(ws)}/cronjobs${appId ? `?app_id=${appId}` : ''}`),
  createCronJob: (ws: number, input: CronJobInput) => api.post<ApiResponse<CronJob>>(`${w(ws)}/cronjobs`, input),
  updateCronJob: (ws: number, cronId: number, input: CronJobInput) => api.put<ApiResponse<CronJob>>(`${w(ws)}/cronjobs/${cronId}`, input),
  runCronJobNow: (ws: number, cronId: number) => api.post<ApiResponse<Job>>(`${w(ws)}/cronjobs/${cronId}/run`),
  deleteCronJob: (ws: number, cronId: number) => api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/cronjobs/${cronId}`),

  definitions: (ws: number, appId?: number) =>
    api.get<ApiResponse<JobDefinition[]>>(`${w(ws)}/job-definitions${appId ? `?app_id=${appId}` : ''}`),
  runDefinition: (ws: number, defId: number) => api.post<ApiResponse<Job>>(`${w(ws)}/job-definitions/${defId}/run`),

  // The beforeRelease runs that gated one deployment.
  forDeployment: (ws: number, deploymentId: number) =>
    api.get<ApiResponse<Job[]>>(`${w(ws)}/jobs?deployment_id=${deploymentId}`),
  preRelease: (ws: number, appId: number) =>
    api.get<ApiResponse<JobDefinition | null>>(`${w(ws)}/apps/${appId}/pre-release`),
  setPreRelease: (ws: number, appId: number, body: PreReleaseCommand) =>
    api.put<ApiResponse<JobDefinition>>(`${w(ws)}/apps/${appId}/pre-release`, body),
  removePreRelease: (ws: number, appId: number) =>
    api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/apps/${appId}/pre-release`),
}

export const databaseApi = {
  // Resolved engine defaults (image/version) from the deployment-config catalog.
  engines: (ws: number) => api.get<ApiResponse<EngineDefault[]>>(`${w(ws)}/database-engines`),
  // The database sizes the workspace may pick from (Enterprise); empty without them.
  sizes: (ws: number) => api.get<ApiResponse<DatabaseSizeOffer>>(`${w(ws)}/database-sizes`),
  // Instances (the server).
  list: (ws: number) => api.get<ApiResponse<DatabaseInstance[]>>(`${w(ws)}/databases`),
  get: (ws: number, id: number) => api.get<ApiResponse<DatabaseInstance>>(`${w(ws)}/databases/${id}`),
  // Lightweight live status (one-shot) — a REST fallback for the SSE stream below.
  status: (ws: number, id: number) => api.get<ApiResponse<DBLiveStatus>>(`${w(ws)}/databases/${id}/status`),
  // SSE stream of live status: provisioning progress, upgrade phases, start/stop.
  eventsUrl: (ws: number, id: number) => sseUrl(`${w(ws)}/databases/${id}/events`),
  // SSE stream of live status for every instance in the workspace (list page).
  workspaceEventsUrl: (ws: number) => sseUrl(`${w(ws)}/databases/events`),
  create: (ws: number, name: string, engine: DBEngine, version?: string, node?: string, sizeMb?: number, location?: string, memoryMb?: number, cpuCores?: number, size?: string, storageClass?: string) =>
    api.post<ApiResponse<DatabaseInstance>>(`${w(ws)}/databases`, { name, engine, version, node, size_mb: sizeMb, location, memory_mb: memoryMb, cpu_cores: cpuCores, size, storage_class: storageClass }),
  credentials: (ws: number, id: number) => api.get<ApiResponse<ConnectionInfo>>(`${w(ws)}/databases/${id}/credentials`),
  start: (ws: number, id: number) => api.post<ApiResponse<{ message: string }>>(`${w(ws)}/databases/${id}/start`),
  stop: (ws: number, id: number) => api.post<ApiResponse<{ message: string }>>(`${w(ws)}/databases/${id}/stop`),
  restart: (ws: number, id: number) => api.post<ApiResponse<{ message: string }>>(`${w(ws)}/databases/${id}/restart`),
  setPlacement: (ws: number, id: number, dedicated: boolean) =>
    api.put<ApiResponse<DatabaseInstance>>(`${w(ws)}/databases/${id}/placement`, { dedicated }),
  redeploy: (ws: number, id: number) => api.post<ApiResponse<{ message: string }>>(`${w(ws)}/databases/${id}/redeploy`),
  // Sets CPU and memory limits (0 = unlimited); the instance restarts to apply them.
  resize: (ws: number, id: number, memoryMb: number, cpuCores: number, size?: string) =>
    api.put<ApiResponse<DatabaseInstance>>(`${w(ws)}/databases/${id}/resources`, { memory_mb: memoryMb, cpu_cores: cpuCores, size }),
  syncSizes: (ws: number, id: number) => api.post<ApiResponse<DatabaseInstance>>(`${w(ws)}/databases/${id}/sync-sizes`),
  logsUrl: (ws: number, id: number) => sseUrl(`${w(ws)}/databases/${id}/logs`),
  upgradeOptions: (ws: number, id: number) => api.get<ApiResponse<UpgradeOptions>>(`${w(ws)}/databases/${id}/upgrade`),
  upgradePlan: (ws: number, id: number, version: string) =>
    api.get<ApiResponse<UpgradePlan>>(`${w(ws)}/databases/${id}/upgrade`, { params: { version } }),
  upgrade: (ws: number, id: number, version: string, stopApps: boolean) =>
    api.post<ApiResponse<DatabaseInstance>>(`${w(ws)}/databases/${id}/upgrade`, { version, stop_apps: stopApps }),
  remove: (ws: number, id: number) => api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/databases/${id}`),

  // Networks the instance is attached to (the default is always attached).
  attachNetwork: (ws: number, id: number, networkId: number) =>
    api.post<ApiResponse<DatabaseInstance>>(`${w(ws)}/databases/${id}/networks/${networkId}`),
  detachNetwork: (ws: number, id: number, networkId: number) =>
    api.delete<ApiResponse<DatabaseInstance>>(`${w(ws)}/databases/${id}/networks/${networkId}`),

  // On-demand external port-forward.
  listForwards: (ws: number, id: number) => api.get<ApiResponse<ForwardSession[]>>(`${w(ws)}/databases/${id}/forward`),
  openForward: (ws: number, id: number) => api.post<ApiResponse<ForwardSession>>(`${w(ws)}/databases/${id}/forward`, {}),
  closeForward: (ws: number, id: number, sessionId: string) =>
    api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/databases/${id}/forward/${sessionId}`),

  // Logical databases hosted on an instance.
  listDatabases: (ws: number, id: number) => api.get<ApiResponse<LogicalDatabase[]>>(`${w(ws)}/databases/${id}/databases`),
  createDatabase: (ws: number, id: number, name: string, applicationId?: number | null) =>
    api.post<ApiResponse<{ database: LogicalDatabase; env_injected: boolean }>>(`${w(ws)}/databases/${id}/databases`, { name, application_id: applicationId ?? null }),
  databaseConnection: (ws: number, id: number, dbId: number) =>
    api.get<ApiResponse<ConnectionInfo>>(`${w(ws)}/databases/${id}/databases/${dbId}/connection`),
  removeDatabase: (ws: number, id: number, dbId: number) =>
    api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/databases/${id}/databases/${dbId}`),
  // Read-only user (PostgreSQL): SELECT on every table, now and future.
  enableReadOnlyUser: (ws: number, id: number, dbId: number) =>
    api.post<ApiResponse<LogicalDatabase>>(`${w(ws)}/databases/${id}/databases/${dbId}/readonly-user`),
  disableReadOnlyUser: (ws: number, id: number, dbId: number) =>
    api.delete<ApiResponse<LogicalDatabase>>(`${w(ws)}/databases/${id}/databases/${dbId}/readonly-user`),
}

export const volumeApi = {
  list: (ws: number) => api.get<ApiResponse<Volume[]>>(`${w(ws)}/volumes`),
  // Declared-vs-measured storage summary; served from cached columns (no live df).
  storage: (ws: number) => api.get<ApiResponse<WorkspaceStorage>>(`${w(ws)}/storage`),
  get: (ws: number, id: number) => api.get<ApiResponse<VolumeDetail>>(`${w(ws)}/volumes/${id}`),
  create: (ws: number, name: string, node?: string, sizeMb?: number, driver?: string, driverOpts?: Record<string, string>, location?: string, storageClass?: string) =>
    api.post<ApiResponse<Volume>>(`${w(ws)}/volumes`, { name, node, size_mb: sizeMb, driver, driver_opts: driverOpts, location, storage_class: storageClass }),
  // The classes this workspace may create volumes on, narrowed to its plan.
  storageClasses: (ws: number, location?: string) =>
    api.get<ApiResponse<StorageClassOption[]>>(`${w(ws)}/storage-classes${location ? `?location=${encodeURIComponent(location)}` : ''}`),
  remove: (ws: number, id: number) => api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/volumes/${id}`),
  expand: (ws: number, id: number, sizeMb: number) => api.post<ApiResponse<Volume>>(`${w(ws)}/volumes/${id}/expand`, { size_mb: sizeMb }),

  // Files stored inside a volume.
  listFiles: (ws: number, id: number) => api.get<ApiResponse<VolumeFile[]>>(`${w(ws)}/volumes/${id}/files`),
  uploadFile: (ws: number, id: number, file: File, path?: string) => {
    const form = new FormData()
    form.append('file', file)
    if (path) form.append('path', path)
    return api.post<ApiResponse<{ path: string }>>(`${w(ws)}/volumes/${id}/files`, form, {
      headers: { 'Content-Type': 'multipart/form-data' },
    })
  },
  downloadFile: (ws: number, id: number, path: string) =>
    api.get<Blob>(`${w(ws)}/volumes/${id}/files/download?path=${encodeURIComponent(path)}`, { responseType: 'blob' }),
  deleteFile: (ws: number, id: number, path: string) =>
    api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/volumes/${id}/files?path=${encodeURIComponent(path)}`),

  // Volume backups to the workspace S3 target.
  backupStatus: (ws: number, id: number) =>
    api.get<ApiResponse<VolumeBackupStatus>>(`${w(ws)}/volumes/${id}/backups/status`),
  listBackups: (ws: number, id: number) =>
    api.get<ApiResponse<VolumeBackup[]>>(`${w(ws)}/volumes/${id}/backups`),
  runBackup: (ws: number, id: number) =>
    api.post<ApiResponse<VolumeBackup>>(`${w(ws)}/volumes/${id}/backups`),
  restoreBackup: (ws: number, id: number, backupId: number) =>
    api.post<ApiResponse<Restore>>(`${w(ws)}/volumes/${id}/backups/${backupId}/restore`),
  restores: (ws: number, id: number) => api.get<ApiResponse<Restore[]>>(`${w(ws)}/volumes/${id}/restores`),
  deleteBackup: (ws: number, id: number, backupId: number) =>
    api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/volumes/${id}/backups/${backupId}`),
  verifyBackup: (ws: number, id: number, backupId: number) =>
    api.post<ApiResponse<VerifyResult>>(`${w(ws)}/volumes/${id}/backups/${backupId}/verify`),
  pinBackup: (ws: number, id: number, backupId: number, pinned: boolean) =>
    api.patch<ApiResponse<VolumeBackup>>(`${w(ws)}/volumes/${id}/backups/${backupId}`, { pinned }),
  backupSchedules: (ws: number, id: number) =>
    api.get<ApiResponse<VolumeBackupSchedule[]>>(`${w(ws)}/volumes/${id}/backup-schedules`),
  createBackupSchedule: (ws: number, id: number, body: Omit<VolumeBackupSchedule, 'id' | 'volume_id' | 'last_run_at' | 'created_at'>) =>
    api.post<ApiResponse<VolumeBackupSchedule>>(`${w(ws)}/volumes/${id}/backup-schedules`, body),
  updateBackupSchedule: (ws: number, id: number, scheduleId: number, body: Omit<VolumeBackupSchedule, 'id' | 'volume_id' | 'last_run_at' | 'created_at'>) =>
    api.put<ApiResponse<VolumeBackupSchedule>>(`${w(ws)}/volumes/${id}/backup-schedules/${scheduleId}`, body),
  deleteBackupSchedule: (ws: number, id: number, scheduleId: number) =>
    api.delete<ApiResponse<{ deleted: boolean }>>(`${w(ws)}/volumes/${id}/backup-schedules/${scheduleId}`),
}

// Backups belong to a logical database on an instance.
const b = (ws: number, inst: number, db: number) => `${w(ws)}/databases/${inst}/databases/${db}`

export const backupApi = {
  list: (ws: number, inst: number, db: number) => api.get<ApiResponse<Backup[]>>(`${b(ws, inst, db)}/backups`),
  // Destination is decided server-side: the workspace S3 target when configured, else local.
  run: (ws: number, inst: number, db: number, comment = '') =>
    api.post<ApiResponse<Backup>>(`${b(ws, inst, db)}/backups`, { comment }),
  // Edit a backup's note and retention pin. Omitted fields are left untouched.
  update: (ws: number, inst: number, db: number, id: number, patch: { comment?: string; pinned?: boolean }) =>
    api.patch<ApiResponse<Backup>>(`${b(ws, inst, db)}/backups/${id}`, patch),
  restore: (ws: number, inst: number, db: number, id: number, method: 'normal' | 'force' = 'normal', ageIdentity = '') =>
    api.post<ApiResponse<Restore>>(`${b(ws, inst, db)}/backups/${id}/restore`, { method, age_identity: ageIdentity }),
  restores: (ws: number, inst: number) => api.get<ApiResponse<Restore[]>>(`${w(ws)}/databases/${inst}/restores`),
  restoreFile: (ws: number, inst: number, db: number, file: File, method: 'normal' | 'force' = 'normal') => {
    const form = new FormData()
    form.append('file', file)
    form.append('method', method)
    return api.post<ApiResponse<Restore>>(`${b(ws, inst, db)}/restore-file`, form, {
      headers: { 'Content-Type': 'multipart/form-data' },
    })
  },
  remove: (ws: number, inst: number, db: number, id: number) =>
    api.delete<ApiResponse<{ message: string }>>(`${b(ws, inst, db)}/backups/${id}`),
  download: (ws: number, inst: number, db: number, id: number) =>
    api.get<Blob>(`${b(ws, inst, db)}/backups/${id}/download`, { responseType: 'blob' }),
  schedules: (ws: number, inst: number, db: number) => api.get<ApiResponse<BackupSchedule[]>>(`${b(ws, inst, db)}/backup-schedules`),
  createSchedule: (ws: number, inst: number, db: number, cron: string, maxBackups = 0, retentionDays = 0) =>
    api.post<ApiResponse<BackupSchedule>>(`${b(ws, inst, db)}/backup-schedules`, {
      cron, destination: 'local', max_backups: maxBackups, retention_days: retentionDays,
    }),
  deleteSchedule: (ws: number, inst: number, db: number, id: number) =>
    api.delete<ApiResponse<{ message: string }>>(`${b(ws, inst, db)}/backup-schedules/${id}`),

  // Sets span every database on the instance, so they hang off the instance.
  sets: (ws: number, inst: number) =>
    api.get<ApiResponse<BackupSetsResponse>>(`${w(ws)}/databases/${inst}/backup-sets`),
  runSet: (ws: number, inst: number, comment = '') =>
    api.post<ApiResponse<DatabaseBackupSet>>(`${w(ws)}/databases/${inst}/backup-sets`, { comment }),
  removeSet: (ws: number, inst: number, id: number) =>
    api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/databases/${inst}/backup-sets/${id}`),

  // Reads the bucket, not this workspace's rows. Writes nothing.
  discoverSets: (ws: number) =>
    api.get<ApiResponse<DiscoveredSet[]>>(`${w(ws)}/backup-sets/discover`),
  adoptSet: (ws: number, inst: number, ref: string) =>
    api.post<ApiResponse<AdoptResult>>(`${w(ws)}/databases/${inst}/backup-sets/adopt`, { ref }),
  restoreSet: (ws: number, inst: number, id: number, method: 'normal' | 'force' = 'normal') =>
    api.post<ApiResponse<Restore>>(`${w(ws)}/databases/${inst}/backup-sets/${id}/restore`, { method }),
  verifySet: (ws: number, inst: number, id: number) =>
    api.post<ApiResponse<VerifyResult>>(`${w(ws)}/databases/${inst}/backup-sets/${id}/verify`, {}),
  recoveryKit: (ws: number, inst: number, id: number) =>
    api.get<Blob>(`${w(ws)}/databases/${inst}/backup-sets/${id}/recovery-kit`, { responseType: 'blob' }),
  setSchedules: (ws: number, inst: number) =>
    api.get<ApiResponse<DatabaseBackupSetSchedule[]>>(`${w(ws)}/databases/${inst}/backup-set-schedules`),
  createSetSchedule: (ws: number, inst: number, cron: string, maxSets = 0, retentionDays = 0) =>
    api.post<ApiResponse<DatabaseBackupSetSchedule>>(`${w(ws)}/databases/${inst}/backup-set-schedules`, {
      cron, max_sets: maxSets, retention_days: retentionDays, enabled: true,
    }),
  deleteSetSchedule: (ws: number, inst: number, id: number) =>
    api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/databases/${inst}/backup-set-schedules/${id}`),
}


export const monitoringApi = {
  metrics: (ws: number, app: number) => api.get<ApiResponse<StatsSample>>(`${w(ws)}/apps/${app}/metrics`),
  history: (ws: number, app: number, since = '1h') =>
    api.get<ApiResponse<MetricSample[]>>(`${w(ws)}/apps/${app}/metrics/history?since=${since}`),
}

export const apiKeyApi = {
  list: () => api.get<ApiResponse<ApiKey[]>>('/api-keys'),
  get: (id: number) => api.get<ApiResponse<ApiKey>>(`/api-keys/${id}`),
  create: (input: CreateApiKeyInput) => api.post<ApiResponse<ApiKeyCreated>>('/api-keys', input),
  revoke: (id: number) => api.post<ApiResponse<{ message: string }>>(`/api-keys/${id}/revoke`),
  // Permanently removes a revoked/expired key; active keys must be revoked first.
  remove: (id: number) => api.delete<ApiResponse<{ message: string }>>(`/api-keys/${id}`),
}

export const usageApi = {
  get: (ws: number) => api.get<ApiResponse<WorkspaceUsage>>(`${w(ws)}/usage`),
  // One-shot fallback for the SSE stream below.
  getLive: (ws: number) => api.get<ApiResponse<WorkspaceLiveSample>>(`${w(ws)}/usage/live`),
  liveStreamUrl: (ws: number) => sseUrl(`${w(ws)}/usage/live/stream`),
  // Time-bucketed workspace usage aggregated from stored per-app samples (sparkline).
  history: (ws: number, since = '1h') =>
    api.get<ApiResponse<WorkspaceHistoryPoint[]>>(`${w(ws)}/usage/history`, { params: { since } }),
}

export const serviceAccountApi = {
  list: (ws: number) => api.get<ApiResponse<User[]>>(`${w(ws)}/service-accounts`),
  create: (ws: number, name: string, role: string) =>
    api.post<ApiResponse<User>>(`${w(ws)}/service-accounts`, { name, role }),
  remove: (ws: number, id: number) => api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/service-accounts/${id}`),
  keys: (ws: number, id: number) => api.get<ApiResponse<ApiKey[]>>(`${w(ws)}/service-accounts/${id}/keys`),
  createKey: (ws: number, id: number, input: CreateServiceAccountKeyInput) =>
    api.post<ApiResponse<ApiKeyCreated>>(`${w(ws)}/service-accounts/${id}/keys`, input),
  revokeKey: (ws: number, id: number, keyId: number) =>
    api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/service-accounts/${id}/keys/${keyId}`),
}

export const memberApi = {
  list: (ws: number) => api.get<ApiResponse<Member[]>>(`${w(ws)}/members`),
  updateRole: (ws: number, userId: number, role: string) =>
    api.patch<ApiResponse<{ message: string }>>(`${w(ws)}/members/${userId}`, { role }),
  remove: (ws: number, userId: number) => api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/members/${userId}`),
  invitations: (ws: number) => api.get<ApiResponse<Invitation[]>>(`${w(ws)}/invitations`),
  invite: (ws: number, email: string, role: string) =>
    api.post<ApiResponse<{ id: number; email: string; role: string; token?: string; email_sent: boolean }>>(`${w(ws)}/invitations`, { email, role }),
  revokeInvite: (ws: number, id: number) => api.delete<ApiResponse<{ message: string }>>(`${w(ws)}/invitations/${id}`),
  acceptInvite: (token: string) => api.post<ApiResponse<unknown>>('/workspaces/invitations/accept', { token }),
  auditLogs: (ws: number, page = 0, size = 20, order = 'desc', from = '', to = '') =>
    api.get<PageableResponse<AuditLog>>(`${w(ws)}/audit-logs`, {
      params: { page, size, order, from: from || undefined, to: to || undefined },
    }),
  auditLog: (ws: number, id: number) =>
    api.get<ApiResponse<AuditLogDetail>>(`${w(ws)}/audit-logs/${id}`),
}

// Workspace-wide application events (deploys, container lifecycle, config changes).
export const workspaceEventApi = {
  list: (ws: number, page = 0, size = 20, order = 'desc', severity = '') =>
    api.get<PageableResponse<RecentEvent>>(`${w(ws)}/events`, {
      params: { page, size, order, severity: severity || undefined },
    }),
}

// Enterprise (white_label).
export interface BrandingSettings {
  name?: string
  /** An external URL. An uploaded logo, in `assets`, takes its place. */
  logo_url?: string
  logo_dark_url?: string
  accent?: AccentCode
  accent_policy?: AccentPolicy
  signin_notice?: string
  links?: { label: string; url: string }[]
  /** Whether this licence may CHANGE the branding, not merely show it. */
  editable: boolean
  accents: AccentCode[]
  assets: Partial<Record<BrandAssetSlot, BrandAsset>>
  max_asset_bytes: number
  max_notice_runes: number
}

export type BrandAssetSlot = 'logo' | 'logo_dark' | 'favicon'

// An uploaded brand image. The URL is versioned by content, so it changes on replace.
export interface BrandAsset {
  url: string
  content_type: string
  size: number
  updated_at: string
}

export const brandingApi = {
  get: () => api.get<ApiResponse<BrandingSettings>>('/admin/branding'),
  update: (input: Omit<BrandingSettings, 'editable' | 'accents' | 'assets' | 'max_asset_bytes' | 'max_notice_runes'>) =>
    api.put<ApiResponse<BrandingSettings>>('/admin/branding', input),
  uploadAsset: (slot: BrandAssetSlot, file: File) => {
    const form = new FormData()
    form.append('file', file)
    return api.put<ApiResponse<BrandingSettings>>(`/admin/branding/assets/${slot}`, form, {
      headers: { 'Content-Type': 'multipart/form-data' },
    })
  },
  deleteAsset: (slot: BrandAssetSlot) =>
    api.delete<ApiResponse<BrandingSettings>>(`/admin/branding/assets/${slot}`),
}

export interface SecurityEventFilter {
  kind?: string
  decision?: string
  workspace_id?: number
  before?: number
  limit?: number
}

function eventQuery(f: SecurityEventFilter): string {
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(f)) if (v !== undefined && v !== '' && v !== 0) q.set(k, String(v))
  const s = q.toString()
  return s ? `?${s}` : ''
}

// Security Center (platform admin).
export const securityApi = {
  status: () => api.get<ApiResponse<SecurityStatus>>('/admin/security/status'),
  overview: () => api.get<ApiResponse<SecurityOverview>>('/admin/security/overview'),
  policies: () => api.get<ApiResponse<SecurityPolicy[]>>('/admin/security/policies'),
  savePolicy: (input: SavePolicyInput) => api.put<ApiResponse<SecurityPolicy>>('/admin/security/policies', input),
  deletePolicy: (id: number) => api.delete<ApiResponse<{ deleted: boolean }>>(`/admin/security/policies/${id}`),
  revokePorts: (dryRun: boolean) =>
    api.post<ApiResponse<{ dry_run: boolean; bindings: ApprovedBinding[] | null }>>('/admin/security/ports/revoke', { dry_run: dryRun }),
  events: (f: SecurityEventFilter = {}) => api.get<ApiResponse<SecurityEvent[]>>(`/admin/security/events${eventQuery(f)}`),
  exportEvents: (f: Pick<SecurityEventFilter, 'kind' | 'decision'> = {}) =>
    api.get<Blob>(`/admin/security/events/export${eventQuery(f)}`, { responseType: 'blob' }),
}
