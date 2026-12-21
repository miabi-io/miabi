import { describe, expect, it } from 'vitest'
import { bucketActivity, niceMax } from './installActivity'

const day = (i: number, installs = 1, uninstalls = 0) => ({
  day: new Date(Date.UTC(2026, 0, 1 + i)).toISOString().slice(0, 10),
  installs, uninstalls, upgrades: 0, failures: 0,
})

describe('bucketActivity', () => {
  it('keeps one bucket per day for short periods', () => {
    const b = bucketActivity(Array.from({ length: 30 }, (_, i) => day(i)))
    expect(b).toHaveLength(30)
    expect(b[0].start).toBe(b[0].end)
  })

  it('folds long periods into weeks without losing counts', () => {
    const b = bucketActivity(Array.from({ length: 90 }, (_, i) => day(i, 2, 1)))
    expect(b).toHaveLength(13)
    expect(b[0]).toMatchObject({ start: '2026-01-01', end: '2026-01-07', installs: 14, uninstalls: 7 })
    expect(b.reduce((n, x) => n + x.installs, 0)).toBe(180)
    expect(b[12].installs).toBe(12)
  })
})

describe('niceMax', () => {
  it('rounds up to a readable axis top', () => {
    expect(niceMax(0)).toBe(4)
    expect(niceMax(7)).toBe(10)
    expect(niceMax(13)).toBe(20)
    expect(niceMax(240)).toBe(250)
  })
})
