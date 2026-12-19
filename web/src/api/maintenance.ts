import api from './client'
import type { ApiResponse, PageableResponse } from './types'

export type MaintenanceLevel = 'read_only' | 'full'
export type MaintenanceStatus = 'upcoming' | 'active' | 'ended'
export type MaintenanceSource = 'console' | 'cli' | 'upgrade' | 'env' | 'setting'

export interface MaintenanceWindow {
  id: number
  level: MaintenanceLevel
  message: string
  reason: string
  source: MaintenanceSource
  starts_at: string
  ends_at?: string | null
  ended_at?: string | null
  pause_work: boolean
  notice_minutes: number
  allow_ips?: string[] | null
  cancelled: boolean
  created_by: number
  created_by_name: string
  ended_by?: number | null
  ended_by_name?: string
  created_at: string
  status: MaintenanceStatus
}

export interface MaintenanceState {
  active: MaintenanceWindow | null
  upcoming: MaintenanceWindow[]
  pinned: boolean
}

/** What /info tells everyone, signed in or not. */
export interface MaintenanceNotice {
  level: MaintenanceLevel
  status: MaintenanceStatus
  message: string
  starts_at: string
  ends_at?: string | null
}

export interface MaintenanceQueue {
  name: string
  pending: number
  active: number
  paused: boolean
  held: boolean
}

export interface MaintenancePreflight {
  deployments_in_flight: number
  pipeline_runs_in_flight: number
  backups_in_flight: number
  platform_backups_in_flight: number
  workspace_bundles_in_flight: number
  location_migrations_in_flight: number
  last_platform_backup_at: string | null
  platform_backup_stale: boolean
  nodes_total: number
  nodes_online: number
  runners_total: number
  runners_online: number
  queues: MaintenanceQueue[] | null
  queues_unavailable?: boolean
}

export interface MaintenancePayload {
  level: MaintenanceLevel
  message?: string
  reason?: string
  starts_at?: string
  ends_at?: string
  pause_work?: boolean
  notice_minutes?: number
  allow_ips?: string[]
}

export const maintenanceApi = {
  state: () => api.get<ApiResponse<MaintenanceState>>('/admin/maintenance'),
  history: (page = 0, size = 10) =>
    api.get<PageableResponse<MaintenanceWindow>>('/admin/maintenance/history', { params: { page, size } }),
  preflight: () => api.get<ApiResponse<MaintenancePreflight>>('/admin/maintenance/preflight'),
  start: (payload: MaintenancePayload) => api.post<ApiResponse<MaintenanceWindow>>('/admin/maintenance', payload),
  update: (id: number, payload: MaintenancePayload) =>
    api.patch<ApiResponse<MaintenanceWindow>>(`/admin/maintenance/${id}`, payload),
  end: (id: number) => api.post<ApiResponse<MaintenanceWindow>>(`/admin/maintenance/${id}/end`),
}
