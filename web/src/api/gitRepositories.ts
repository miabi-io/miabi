import api from './client'
import type { ApiResponse, GitRepository, GitAuthType } from './types'

export interface GitRepositoryInput {
  name: string
  display_name?: string
  url: string
  auth_type?: GitAuthType
  username?: string
  secret?: string
}

/** What to probe. Either git_repo or a git_repository_id carrying a URL is required. */
export interface GitInspectInput {
  git_repo?: string
  git_ref?: string
  git_repository_id?: number | null
  /** Where the app would find its Dockerfile; dockerfile is relative to source_path. */
  source_path?: string
  dockerfile?: string
}

export interface GitInspectStep {
  name: string
  uses?: string
  image?: string
  continue_on_error?: boolean
}

/** What a repository holds: how it builds, and whether it carries pipeline-as-code. */
export interface GitInspectResult {
  ref: string
  commit: string
  /** The ref, or the default branch's name when no ref was given. */
  branch?: string
  has_dockerfile: boolean
  /** The Dockerfile's final-stage EXPOSE ports; empty when it has none or only variable ones. */
  exposed_ports?: { port: number; protocol: 'tcp' | 'udp' }[]
  has_pipeline: boolean
  pipeline_path?: string
  pipeline_name?: string
  /** Set when a pipeline file exists but does not parse; has_pipeline is then false. */
  pipeline_error?: string
  steps?: GitInspectStep[]
  push_branches?: string[]
  triggers_push?: boolean
  manual?: boolean
  schedule?: string
  spec?: string
}

const base = (ws: number) => `/workspaces/${ws}/git-repositories`

export const gitRepositoryApi = {
  list: (ws: number) => api.get<ApiResponse<GitRepository[]>>(base(ws)),
  get: (ws: number, id: number) => api.get<ApiResponse<GitRepository>>(`${base(ws)}/${id}`),
  create: (ws: number, input: GitRepositoryInput) => api.post<ApiResponse<GitRepository>>(base(ws), input),
  update: (ws: number, id: number, input: GitRepositoryInput) => api.patch<ApiResponse<GitRepository>>(`${base(ws)}/${id}`, input),
  // A failed check is a 400 carrying the reason, and is persisted just the same.
  test: (ws: number, id: number) => api.post<ApiResponse<GitRepository>>(`${base(ws)}/${id}/test`),
  remove: (ws: number, id: number) => api.delete<ApiResponse<{ message: string }>>(`${base(ws)}/${id}`),
  /** Clones the repo server-side to detect a Dockerfile or pipeline, so it is slower than a normal call. */
  inspect: (ws: number, input: GitInspectInput) =>
    api.post<ApiResponse<GitInspectResult>>(`/workspaces/${ws}/git/inspect`, input),
}
