export type SortValue = string | number | boolean | null | undefined

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })

function isEmpty(v: SortValue): boolean {
  return v === null || v === undefined || v === ''
}

// Empty values go last in both directions, so "never deployed" never leads a list.
export function compareSortValues(a: SortValue, b: SortValue, desc: boolean): number {
  const ea = isEmpty(a)
  const eb = isEmpty(b)
  if (ea || eb) return ea === eb ? 0 : ea ? 1 : -1
  let c: number
  if (typeof a === 'string' && typeof b === 'string') c = collator.compare(a, b)
  else c = Number(a) - Number(b)
  return desc ? -c : c
}

export function timeValue(ts?: string | null): number | null {
  if (!ts) return null
  const t = Date.parse(ts)
  return Number.isNaN(t) ? null : t
}

// Mirrors the API's statusRank: trouble first, then work in progress, idle, healthy.
export function statusRank(status?: string | null): number {
  switch (status) {
    case 'failed': case 'error': case 'exited': case 'unhealthy': case 'no_container': case 'degraded': case 'offline':
      return 0
    case 'deploying': case 'provisioning': case 'pending': case 'starting': case 'restarting': case 'stopping':
    case 'deleting': case 'building': case 'upgrading': case 'restoring':
      return 1
    case 'stopped': case 'created': case 'canceled': case 'skipped': case 'unknown': case '': case null: case undefined:
      return 2
  }
  return 3
}

export function sortItems<T>(
  items: readonly T[],
  value: (item: T) => SortValue,
  desc: boolean,
  opts: { pinned?: (item: T) => boolean; tiebreak?: (item: T) => string } = {},
): T[] {
  const { pinned, tiebreak } = opts
  return [...items].sort((a, b) => {
    if (pinned) {
      const pa = pinned(a)
      if (pa !== pinned(b)) return pa ? -1 : 1
    }
    const c = compareSortValues(value(a), value(b), desc)
    if (c !== 0 || !tiebreak) return c
    return collator.compare(tiebreak(a), tiebreak(b))
  })
}
