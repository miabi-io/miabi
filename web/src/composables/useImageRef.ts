import { reactive, watchEffect } from 'vue'
import { registryApi } from '@/api/registry'
import { useWorkspaceStore } from '@/stores/workspace'
import { displayImageRef } from '@/utils/imageRef'

// One registry lookup per workspace for the whole session, not one per view.
const hosts = reactive(new Map<number, string>())
const pending = new Set<number>()

function loadHost(workspaceId: number) {
  if (hosts.has(workspaceId) || pending.has(workspaceId)) return
  pending.add(workspaceId)
  registryApi
    .info(workspaceId)
    .then((res) => hosts.set(workspaceId, res.data.data.enabled ? res.data.data.host : ''))
    .catch(() => {})
    .finally(() => pending.delete(workspaceId))
}

export function useImageRef() {
  const ws = useWorkspaceStore()
  watchEffect(() => {
    if (ws.currentWorkspaceId) loadHost(ws.currentWorkspaceId)
  })
  return (ref: string | null | undefined): string => {
    const id = ws.currentWorkspaceId
    return displayImageRef(ref, id ? hosts.get(id) ?? '' : '', id, ws.currentWorkspace?.name ?? '')
  }
}
