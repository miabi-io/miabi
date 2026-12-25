import type { ControlManagerFinding } from '@/api/types'
import { relativeTime } from '@/utils/time'

export const KIND_LABELS: Record<string, string> = {
  container: 'Container',
  service: 'Swarm service',
  volume: 'Data volume',
  gateway: 'Node gateway',
}

export const ACTION_LABELS: Record<string, string> = {
  redeploy: 'Redeploy in place',
  start: 'Start it again',
  restore: 'Restore from a backup',
  none: 'Nothing Miabi may do',
  remove: 'Remove',
  import: 'Import',
}

export function kindLabel(f: ControlManagerFinding): string {
  const kind = KIND_LABELS[f.kind] ?? f.kind
  if (f.class === 'stopped') return `${kind}, stopped outside Miabi`
  return f.class === 'start_failed' ? `${kind}, could not rejoin its network` : kind
}

// The admin is not a workspace member, so findings open on the admin side, never on the workspace's pages.
export function findingLink(key: string) {
  return { name: 'admin-reconciliation-finding', params: { key } }
}

export function restoreLabel(f: ControlManagerFinding): string {
  if (f.kind === 'gateway') return 'Repair'
  return f.class === 'stopped' || f.class === 'start_failed' ? 'Start' : 'Redeploy'
}

export function restoreHint(f: ControlManagerFinding, now: number): string {
  const r = f.restore
  if (!r) return ''
  if (!r.available) {
    return r.from === 'recovery-point' ? 'No completed recovery point to restore' : 'No completed backup to restore'
  }
  const taken = r.created_at ? relativeTime(r.created_at, now) : ''
  const what = r.from === 'recovery-point' ? `recovery point ${r.ref ?? ''}` : 'backup'
  return `Restore ${what}${taken ? ` from ${taken}` : ''}`.trim()
}
