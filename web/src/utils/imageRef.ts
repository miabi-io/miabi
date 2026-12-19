// Storage keeps the rename-proof ws_<id> namespace, but people push and pull with the workspace name, which the registry also accepts.
export function displayImageRef(text: string | null | undefined, host: string, workspaceId: number | null, workspaceName: string): string {
  if (!text) return text ?? ''
  if (!host || !workspaceId || !workspaceName) return text
  return text.replaceAll(`${host}/ws_${workspaceId}/`, `${host}/${workspaceName}/`)
}
