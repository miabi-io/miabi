import api from './client'
import type { ApiResponse, PageableResponse } from './types'

export type InsightsPeriod = '7d' | '30d' | '90d' | '12m'

export interface MarketplaceSettings {
  enabled: boolean
  url: string
  official_url: string
  pinned: boolean
  can_customize: boolean
  active_url: string
  using_official_fallback: boolean
  templates: number
  synced_at?: string
  generated_at?: string
  last_error?: string
}

export interface InsightCounts {
  active: number
  orphaned: number
  outdated: number
  installs: number
  uninstalls: number
  upgrades: number
  failures: number
}

export interface TemplateInsight extends InsightCounts {
  name: string
  display_name: string
  source: string
  category?: string
  icon?: string
  version?: string
  verified?: boolean
  deprecated?: boolean
  in_catalog: boolean
  global_installs?: number
  global_active?: number
  last_installed_at?: string
}

export interface Insights {
  summary: InsightCounts & { since: string; templates: number; in_use: number }
  templates: TemplateInsight[]
}

export interface InstallRow {
  id: number
  workspace_id: number
  workspace_name: string
  display_name?: string
  source: string
  version: string
  outdated: boolean
  status: 'live' | 'orphaned'
  installed_at: string
}

export interface DayPoint {
  day: string
  installs: number
  uninstalls: number
  upgrades: number
  failures: number
}

export interface TemplateInsightDetail {
  template: TemplateInsight
  versions: { version: string; active: number }[]
  daily: DayPoint[]
  installs: InstallRow[]
}

export interface TemplateInstallEvent {
  id: number
  occurred_at: string
  install_id: number
  workspace_id: number
  template_name: string
  source: string
  version: string
  from_version?: string
  action: 'installed' | 'upgraded' | 'uninstalled' | 'install_failed' | 'upgrade_failed'
  reason?: string
  error?: string
}

export const adminMarketplaceApi = {
  settings: () => api.get<ApiResponse<MarketplaceSettings>>('/admin/marketplace/settings'),
  updateSettings: (url: string) => api.put<ApiResponse<MarketplaceSettings>>('/admin/marketplace/settings', { url }),
  sync: () => api.post<ApiResponse<MarketplaceSettings>>('/admin/marketplace/sync'),
  insights: (period: InsightsPeriod) => api.get<ApiResponse<Insights>>('/admin/marketplace/insights', { params: { period } }),
  template: (name: string, period: InsightsPeriod) =>
    api.get<ApiResponse<TemplateInsightDetail>>(`/admin/marketplace/insights/${encodeURIComponent(name)}`, { params: { period } }),
  events: (name: string, page: number, size = 20) =>
    api.get<PageableResponse<TemplateInstallEvent>>(`/admin/marketplace/insights/${encodeURIComponent(name)}/events`, { params: { page, size } }),
}
