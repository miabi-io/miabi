import type { DayPoint } from '@/api/adminMarketplace'

export interface ActivityBucket {
  start: string
  end: string
  installs: number
  uninstalls: number
}

// Past this many days a bar per day gets thinner than a pixel pair, so the chart switches to weeks.
export const WEEKLY_AFTER_DAYS = 60

export function bucketActivity(daily: DayPoint[]): ActivityBucket[] {
  const step = daily.length > WEEKLY_AFTER_DAYS ? 7 : 1
  const out: ActivityBucket[] = []
  for (let i = 0; i < daily.length; i += step) {
    const slice = daily.slice(i, i + step)
    out.push({
      start: slice[0].day,
      end: slice[slice.length - 1].day,
      installs: slice.reduce((n, d) => n + d.installs, 0),
      uninstalls: slice.reduce((n, d) => n + d.uninstalls, 0),
    })
  }
  return out
}

export function niceMax(n: number): number {
  if (n <= 4) return 4
  const mag = 10 ** Math.floor(Math.log10(n))
  for (const m of [1, 2, 2.5, 5, 10]) {
    if (m * mag >= n) return m * mag
  }
  return 10 * mag
}
