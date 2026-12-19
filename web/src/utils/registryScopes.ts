// Each level includes the ones before it, so a key stores only its highest registry scope.
export const registryLevels = [
  { value: '', label: 'apiKeys.registry.none' },
  { value: 'registry_read', label: 'apiKeys.registry.pull' },
  { value: 'registry_write', label: 'apiKeys.registry.push' },
  { value: 'registry_delete', label: 'apiKeys.registry.delete' },
] as const

const rank: Record<string, number> = { registry_read: 1, registry_write: 2, registry_delete: 3 }

export function withRegistryLevel(general: string[], level: string): string[] {
  return level ? [...general, level] : [...general]
}

// Older keys may carry registry_read next to registry_write; the lower one says nothing more.
export function visibleScopes(scopes: string[] | null | undefined): string[] {
  const list = scopes && scopes.length ? scopes : ['read']
  const top = Math.max(0, ...list.map((s) => rank[s] ?? 0))
  return list.filter((s) => !(s in rank) || rank[s] === top)
}
