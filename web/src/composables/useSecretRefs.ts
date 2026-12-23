import { ref, watch, type Ref } from 'vue'
import { secretApi } from '@/api/secrets'

// Same grammar as the server's env resolver, so only refs it would resolve are considered.
export const secretRefPattern = /\$\{\{\s*secrets\.([A-Za-z][A-Za-z0-9_-]{0,62})\s*\}\}/g

export function secretRefNames(value: string): string[] {
  return [...new Set([...value.matchAll(secretRefPattern)].map((m) => m[1]))]
}

export class MissingSecretError extends Error {}

// The list search is a substring match, so the exact name is picked out client-side.
export async function findSecretByName(workspaceId: number, name: string) {
  return ((await secretApi.list(workspaceId, name, 0, 100)).data.data ?? []).find((s) => s.name === name)
}

export async function revealSecretByName(workspaceId: number, name: string): Promise<string> {
  const found = await findSecretByName(workspaceId, name)
  if (!found) throw new MissingSecretError(name)
  return (await secretApi.reveal(workspaceId, found.id)).data.data?.value ?? ''
}

export async function resolveSecretRefs(workspaceId: number, value: string): Promise<string> {
  const values = new Map<string, string>()
  for (const name of secretRefNames(value)) values.set(name, await revealSecretByName(workspaceId, name))
  return value.replace(secretRefPattern, (_, name: string) => values.get(name) ?? '')
}

interface EnvLike { value: string; is_secret: boolean }

export function useMissingSecretRefs(vars: Ref<EnvLike[]>, workspaceId: Ref<number | null | undefined>) {
  const missing = ref<Set<string>>(new Set())
  let seq = 0
  async function check() {
    const mine = ++seq
    const id = workspaceId.value
    const names = [...new Set(vars.value.filter((e) => !e.is_secret).flatMap((e) => secretRefNames(e.value)))]
    if (!id || names.length === 0) { missing.value = new Set(); return }
    try {
      const found = await Promise.all(names.map((n) => findSecretByName(id, n)))
      if (mine === seq) missing.value = new Set(names.filter((_, i) => !found[i]))
    } catch {
      // A failed check must not flag every reference as missing.
      if (mine === seq) missing.value = new Set()
    }
  }
  watch(vars, check)
  function missingRefsOf(e: EnvLike): string[] {
    return e.is_secret ? [] : secretRefNames(e.value).filter((n) => missing.value.has(n))
  }
  return { missing, missingRefsOf }
}
