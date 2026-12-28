import api from './client'
import type { ApiResponse, Cluster, ExternalCertificateOption } from './types'
import type { ProxyIsolation } from './nodes'

export interface ClusterUpdate {
  display_name?: string
  location_code?: string
  visibility?: Cluster['visibility']
  /** Dedicates the location to one organization; 0 releases it back to shared. */
  organization_id?: number
  /** Accepts what a change of organization does to existing tenants; the API refuses an owner change without it (409). */
  acknowledge?: boolean
  cordoned?: boolean
  external_base_domain?: string
  external_cert_provider?: string
  /** 0 goes back to one certificate per app. */
  external_certificate_id?: number
  service_endpoint_mode?: 'vip' | 'dnsrr'
  ingress_ip?: string
  ingress_ipv6?: string
  ingress_hostname?: string
}

/** One organization's share of a location, for the warning shown before its owner changes. */
export interface TenantWorkloads {
  organization_id: number
  /** Empty for the workspaces that belong to no organization. */
  name?: string
  workloads: number
}

/** What a change of owning organization would affect in a location. */
export interface DedicationImpact {
  cluster_id: number
  workloads: number
  /** Organizations with workloads here, largest share first. */
  tenants: TenantWorkloads[]
}

export interface ConvertIngressInput {
  action: 'gateway' | 'join'
  target_cluster_id?: number
}

/** Omitted address fields keep their value. */
export interface ClusterGatewayInput {
  server_id: number
  ingress_ip?: string
  ingress_ipv6?: string
  ingress_hostname?: string
}

// The admin cluster inventory: every node belongs to exactly one cluster.
/** One gateway's latest poll of a location's config; status compares what it holds with what it would get now. */
export interface ClusterGatewayInstance {
  gateway: string
  node_id?: number
  endpoint: 'cluster' | 'node'
  remote_ip?: string
  version?: string
  checksum: string
  seen_at: string
  status: 'in_sync' | 'syncing' | 'offline' | 'not_serving'
  current_checksum?: string
}

export interface ClusterProxyIsolation {
  /** Also covers nodes that join later. */
  enabled: boolean
  /** On Swarm, a node without isolation can still reach apps on the isolated ones. */
  shared_overlay: boolean
  nodes: (ProxyIsolation & { id: number; name: string })[]
}

export interface ClusterMetadataGuard {
  enabled: boolean
  /** MIABI_METADATA_GUARD decides for every cluster. */
  env_managed: boolean
  nodes: {
    id: number
    name: string
    state: 'off' | 'applied' | 'failed' | 'unsupported' | 'unknown'
    reason?: string
    dropped: number
  }[]
}

export const clustersApi = {
  list: () => api.get<ApiResponse<Cluster[]>>('/admin/clusters'),
  get: (id: number | string) => api.get<ApiResponse<Cluster>>(`/admin/clusters/${id}`),
  update: (id: number, body: ClusterUpdate) => api.patch<ApiResponse<Cluster>>(`/admin/clusters/${id}`, body),
  gateways: (id: number) =>
    api.get<ApiResponse<{ gateways: ClusterGatewayInstance[] }>>(`/admin/clusters/${id}/gateways`),
  proxyIsolation: (id: number) =>
    api.get<ApiResponse<ClusterProxyIsolation>>(`/admin/clusters/${id}/proxy-isolation`),
  setProxyIsolation: (id: number, enabled: boolean) =>
    api.put<ApiResponse<ClusterProxyIsolation>>(`/admin/clusters/${id}/proxy-isolation`, { enabled }),
  metadataGuard: (id: number) =>
    api.get<ApiResponse<ClusterMetadataGuard>>(`/admin/clusters/${id}/metadata-guard`),
  setMetadataGuard: (id: number, enabled: boolean) =>
    api.put<ApiResponse<ClusterMetadataGuard>>(`/admin/clusters/${id}/metadata-guard`, { enabled }),
  externalCertificates: (id: number) =>
    api.get<ApiResponse<ExternalCertificateOption[]>>(`/admin/clusters/${id}/external-certificates`),
  // What a change of owning organization would affect here. Read before asking for one.
  dedication: (id: number) => api.get<ApiResponse<DedicationImpact>>(`/admin/clusters/${id}/dedication`),
  setGateway: (id: number, body: ClusterGatewayInput) =>
    api.put<ApiResponse<Cluster>>(`/admin/clusters/${id}/gateway`, body),
  convertIngress: (id: number, body: ConvertIngressInput) =>
    api.post<ApiResponse<{ message: string }>>(`/admin/clusters/${id}/convert`, body),
}
