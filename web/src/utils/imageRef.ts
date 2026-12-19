// Storage keeps the rename-proof ws_<id> namespace, but people push and pull with the workspace name, which the registry also accepts.
export function displayImageRef(ref: string | null | undefined, host: string, workspaceId: number | null, workspaceName: string): string {
  if (!ref) return ref ?? ''
  if (!host || !workspaceId || !workspaceName) return ref
  const stored = `${host}/ws_${workspaceId}/`
  return ref.startsWith(stored) ? `${host}/${workspaceName}/${ref.slice(stored.length)}` : ref
}
