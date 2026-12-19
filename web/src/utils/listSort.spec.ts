// Copyright (c) 2026 Jonas Kaninda.
//
// This file is part of Miabi.
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.
//
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, it } from 'vitest'
import { compareSortValues, sortItems, statusRank, timeValue } from './listSort'

describe('compareSortValues', () => {
  it('orders names naturally and ignores case', () => {
    const names = ['app-10', 'App-2', 'app-1']
    expect([...names].sort((a, b) => compareSortValues(a, b, false))).toEqual(['app-1', 'App-2', 'app-10'])
  })

  it('keeps empty values last in both directions', () => {
    const vals = [null, 3, undefined, 1, '']
    expect([...vals].sort((a, b) => compareSortValues(a, b, false)).slice(0, 2)).toEqual([1, 3])
    expect([...vals].sort((a, b) => compareSortValues(a, b, true)).slice(0, 2)).toEqual([3, 1])
  })
})

describe('timeValue', () => {
  it('returns null for missing or invalid timestamps', () => {
    expect(timeValue(undefined)).toBeNull()
    expect(timeValue('nope')).toBeNull()
    expect(timeValue('2026-01-01T00:00:00Z')).toBe(Date.UTC(2026, 0, 1))
  })
})

describe('statusRank', () => {
  it('puts trouble before work in progress, idle and healthy', () => {
    expect(statusRank('failed')).toBeLessThan(statusRank('deploying'))
    expect(statusRank('deploying')).toBeLessThan(statusRank('stopped'))
    expect(statusRank('stopped')).toBeLessThan(statusRank('running'))
  })
})

describe('sortItems', () => {
  const items = [
    { name: 'b', size: 2 },
    { name: 'a', size: 2 },
    { name: 'c', size: 1 },
  ]

  it('floats pinned items and breaks ties by the tiebreak', () => {
    const out = sortItems(items, (i) => i.size, true, { pinned: (i) => i.name === 'c', tiebreak: (i) => i.name })
    expect(out.map((i) => i.name)).toEqual(['c', 'a', 'b'])
  })

  it('does not mutate the input', () => {
    sortItems(items, (i) => i.name, false)
    expect(items[0].name).toBe('b')
  })
})
