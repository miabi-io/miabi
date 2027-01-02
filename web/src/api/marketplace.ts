import api, { sseUrl } from './client'
import type { ApiResponse, DatabaseInstance } from './types'

// TemplateInput is an install-wizard question.
export interface TemplateInput {
  key: string
  label?: string
  help?: string
  type?: 'string' | 'password' | 'bool' | 'select' | 'number' | 'secret'
  default?: string
  placeholder?: string
  pattern?: string
  options?: string[]
  required?: boolean
  generate?: boolean
  length?: number
}

// Credits whoever packaged the template, distinct from the upstream project's homepage.
export interface TemplateAuthor {
  name: string
  email?: string
  website?: string
}

// `name` is the stable template handle (formerly `slug`); `display_name` is the catalog label.
export interface CatalogEntry {
  name: string
  display_name: string
  description: string
  category: string
  icon?: string
  tags?: string[]
  homepage?: string
  author?: TemplateAuthor
  source: 'official' | 'custom' | 'community' | string
  version: string
  versions: string[]
  applications: number
  databases: number
  volumes: number
  configs: number
  jobs?: number
  db_only: boolean
  inputs?: TemplateInput[]
  updated?: string
  deprecated?: boolean
  deprecation_note?: string
  verified?: boolean
  installs?: number
  active?: number
  replaced_by?: string
  deprecated_versions?: string[]
}

export interface ManifestDatabase {
  name: string
  engine: 'postgres' | 'mysql' | 'mariadb' | 'redis' | string
  version?: string
  placement?: 'auto' | 'dedicated' | 'shared'
  // The size the template gives the instance; a sized database always gets an instance of its own.
  resources?: { memory?: string; cpu?: string }
}

// Content is rendered at install time.
export interface ManifestConfig {
  name: string
  files: Record<string, string>
  mode?: string
  sensitive?: boolean
  delimiters?: string[]
}

export interface TemplateManifest {
  metadata: {
    name: string
    displayName: string
    version: string
    description?: string
    category?: string
    icon?: string
    homepage?: string
    author?: TemplateAuthor
    tags?: string[]
  }
  inputs?: TemplateInput[]
  databases?: ManifestDatabase[]
  volumes?: { name: string }[]
  configs?: ManifestConfig[]
  stack?: { env?: Record<string, string> }
  applications?: ManifestApp[]
  jobs?: ManifestJob[]
}

export interface AppCondition {
  input: string
  equals?: string
  in?: string[]
}

export interface ManifestApp {
  name: string
  image: string
  tag?: string
  env?: Record<string, string>
  mounts?: { volume?: string; config?: string; path: string }[]
  when?: AppCondition
}

// Exactly one of schedule and runPolicy is set.
export interface ManifestJob {
  name: string
  app: string
  schedule?: string
  runPolicy?: 'beforeRelease' | 'onRelease'
  env?: Record<string, string>
  when?: AppCondition
}

export interface TemplateDetail {
  entry: CatalogEntry
  manifest: TemplateManifest | null
}

export interface InstallInput {
  name: string
  version?: string
  display_name?: string
  inputs?: Record<string, string>
  placements?: Record<string, number>
  placement_modes?: Record<string, string>
  location?: string
}

export interface InstallResult {
  template: string
  display_name: string
  version: string
  install_id?: number
  stack?: { id: number; name: string }
  apps?: { id: number; name: string }[]
  databases?: { id: number; name: string }[]
  volumes?: { id: number; name: string }[]
  configs?: { id: number; name: string }[]
  routes?: { id: number; name: string; hosts?: string[] }[]
  jobs?: { id: number; kind: 'cronjob' | 'job'; name: string }[]
  // Problems the install worked around, e.g. a route skipped for lack of a domain.
  warnings?: string[]
}

// --- Async install progress (SSE) ---

export type InstallPhaseStatus = 'pending' | 'active' | 'done' | 'error' | 'warning'

// InstallPhase is one step of an install, rendered as a stepper row.
export interface InstallPhase {
  key: string
  label: string
  status: InstallPhaseStatus
}

export type InstallJobStatus = 'running' | 'succeeded' | 'failed'

// InstallJob is the live snapshot streamed while a template installs.
export interface InstallJob {
  id: string
  status: InstallJobStatus
  phases: InstallPhase[]
  message?: string
  warnings?: string[]
  result?: InstallResult
  error?: string
}

// InstallAppRef links an install to an application it created.
export interface InstallAppRef {
  id: number
  name: string
  display_name: string
  status: string
}

export interface TemplateInstallView {
  id: number
  workspace_id: number
  source: string
  template_name: string
  template_display_name: string
  version: string
  stack_id?: number
  apps?: InstallAppRef[]
  app_ids?: number[]
  database_ids?: number[]
  volume_ids?: number[]
  inputs?: Record<string, string>
  created_at: string
  latest_version: string
  update_available: boolean
}

// error is set (non-fatal) when removal failed.
export interface RemovedResource {
  kind: string
  name: string
  error?: string
}

// Left running because something outside the install still uses it.
export interface KeptResource {
  kind: string
  name: string
  databases?: string[]
  apps?: number
}

export interface UninstallResult {
  removed: RemovedResource[] | null
  kept?: KeptResource[]
  failed: number
}

export interface UpgradeEnvChange {
  key: string
  kind: 'added' | 'removed' | 'changed'
  secret: boolean
  templated: boolean
}

export interface UpgradeAppChange {
  app_id: number
  name: string
  old_image?: string
  new_image?: string
  image_changed: boolean
  env: UpgradeEnvChange[]
  new_mounts: string[]
  command_changed: boolean
  new_command?: string[]
  entrypoint_changed: boolean
  new_entrypoint?: string[]
}

export interface UpgradeJobChange {
  name: string
  app: string
  kind: 'added' | 'removed' | 'changed'
  schedule?: string
  run_policy?: ManifestJob['runPolicy']
}

export type UpgradeInput = TemplateInput

export interface UpgradePlan {
  from_version: string
  to_version: string
  apps: UpgradeAppChange[]
  new_volumes: string[]
  new_configs: string[]
  new_databases: string[]
  added_apps: string[]
  removed_apps: string[]
  jobs?: UpgradeJobChange[]
  new_inputs: UpgradeInput[]
  warnings: string[]
  releases?: ReleaseNote[]
  breaking?: boolean
  latest_version?: string
}

export interface ReleaseNote {
  version: string
  released?: string
  notes?: string
  breaking?: boolean
  requires_from?: string
}

export interface UpgradeApplyResult {
  from_version: string
  to_version: string
  apps_bumped: string[]
  env_applied: string[]
  new_volumes: string[]
  new_configs: string[]
  configs_updated?: string[]
  jobs_created?: string[]
  jobs_updated?: string[]
  jobs_removed?: string[]
  warnings: string[]
}

const w = (ws: number) => `/workspaces/${ws}`

export const marketplaceApi = {
  // Catalog (official + this workspace's custom imports).
  templates: (ws: number) => api.get<ApiResponse<CatalogEntry[]>>(`${w(ws)}/marketplace/templates`),
  template: (ws: number, slug: string, version = '') =>
    api.get<ApiResponse<TemplateDetail>>(`${w(ws)}/marketplace/templates/${slug}${version ? `?version=${encodeURIComponent(version)}` : ''}`),
  install: (ws: number, input: InstallInput) =>
    api.post<ApiResponse<InstallResult>>(`${w(ws)}/marketplace/install`, input),
  // Async install: start a job, then stream its progress over SSE.
  startInstall: (ws: number, input: InstallInput) =>
    api.post<ApiResponse<InstallJob>>(`${w(ws)}/marketplace/install/jobs`, input),
  // Database instances an install into a location may reuse or pin ('' = the workspace default).
  databases: (ws: number, location = '') =>
    api.get<ApiResponse<DatabaseInstance[]>>(`${w(ws)}/marketplace/databases${location ? `?location=${encodeURIComponent(location)}` : ''}`),
  installJob: (ws: number, id: string) =>
    api.get<ApiResponse<InstallJob>>(`${w(ws)}/marketplace/install/jobs/${id}`),
  installJobEventsUrl: (ws: number, id: string) =>
    sseUrl(`${w(ws)}/marketplace/install/jobs/${id}/events`),
  import: (ws: number, yaml: string) =>
    api.post<ApiResponse<CatalogEntry>>(`${w(ws)}/marketplace/templates/import`, { yaml }),
  // Custom-template editing (official templates are read-only).
  templateRaw: (ws: number, slug: string, version = '') =>
    api.get<ApiResponse<{ name: string; yaml: string }>>(
      `${w(ws)}/marketplace/templates/${slug}/raw${version ? `?version=${encodeURIComponent(version)}` : ''}`,
    ),
  updateTemplate: (ws: number, slug: string, yaml: string) =>
    api.put<ApiResponse<CatalogEntry>>(`${w(ws)}/marketplace/templates/${slug}`, { yaml }),
  deleteTemplate: (ws: number, slug: string) =>
    api.delete<ApiResponse<{ deleted: boolean }>>(`${w(ws)}/marketplace/templates/${slug}`),
  installs: (ws: number) => api.get<ApiResponse<TemplateInstallView[]>>(`${w(ws)}/marketplace/installs`),
  upgradePlan: (ws: number, id: number, version = '') =>
    api.get<ApiResponse<UpgradePlan>>(
      `${w(ws)}/marketplace/installs/${id}/upgrade/plan${version ? `?version=${encodeURIComponent(version)}` : ''}`,
    ),
  upgrade: (ws: number, id: number, version = '', inputs: Record<string, string> = {}) =>
    api.post<ApiResponse<UpgradeApplyResult>>(`${w(ws)}/marketplace/installs/${id}/upgrade`, { version, inputs }),
  uninstall: (ws: number, id: number) =>
    api.delete<ApiResponse<UninstallResult>>(`${w(ws)}/marketplace/installs/${id}`),
}
