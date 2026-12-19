import api from './client'
import type { ApiResponse } from './types'

export type PinKind = 'application' | 'database' | 'volume' | 'stack'

export interface Pin {
  kind: PinKind
  resource_id: number
  created_at: string
  name: string
  display_name?: string
}

const base = (ws: number) => `/workspaces/${ws}/pins`

export const pinApi = {
  list: (ws: number) => api.get<ApiResponse<Pin[]>>(base(ws)),
  pin: (ws: number, kind: PinKind, id: number) => api.put<ApiResponse<unknown>>(`${base(ws)}/${kind}/${id}`),
  unpin: (ws: number, kind: PinKind, id: number) => api.delete<ApiResponse<unknown>>(`${base(ws)}/${kind}/${id}`),
}
