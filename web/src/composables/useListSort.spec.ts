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

import { beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick, reactive, ref } from 'vue'
import { useListSort } from './useListSort'

const store = new Map<string, string>()
vi.stubGlobal('localStorage', {
  getItem: (k: string) => store.get(k) ?? null,
  setItem: (k: string, v: string) => { store.set(k, v) },
  clear: () => store.clear(),
})

const route = reactive({ query: {} as Record<string, string> })
const replace = vi.fn((to: { query: Record<string, string> }) => { route.query = to.query })
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace }) }))

const rows = ref([
  { name: 'beta', created: 1 },
  { name: 'alpha', created: 3 },
  { name: 'gamma', created: 2 },
])

function make(opts: { defaultDesc?: boolean } = {}) {
  return useListSort(rows, {
    list: 'test',
    defaultSort: 'name',
    descFirst: ['created'],
    columns: { name: (r) => r.name, created: (r) => r.created },
    ...opts,
  })
}

describe('useListSort', () => {
  beforeEach(() => {
    localStorage.clear()
    route.query = {}
    replace.mockClear()
  })

  it('sorts by the default column', () => {
    expect(make().sorted.value.map((r) => r.name)).toEqual(['alpha', 'beta', 'gamma'])
  })

  it('sorts date columns newest first on the first click and flips on the second', async () => {
    const s = make()
    s.sortBy('created')
    expect(s.sorted.value.map((r) => r.created)).toEqual([3, 2, 1])
    await nextTick()
    expect(route.query).toEqual({ sort: 'created', dir: 'desc' })
    s.sortBy('created')
    expect(s.sorted.value.map((r) => r.created)).toEqual([1, 2, 3])
  })

  it('prefers the URL over the stored choice', () => {
    localStorage.setItem('miabi.sort.test', JSON.stringify({ key: 'created', desc: true }))
    route.query = { sort: 'name', dir: 'desc' }
    expect(make().state.value).toEqual({ key: 'name', desc: true })
  })

  it('falls back to the stored choice and ignores unknown columns', () => {
    localStorage.setItem('miabi.sort.test', JSON.stringify({ key: 'created', desc: true }))
    expect(make().state.value).toEqual({ key: 'created', desc: true })
    route.query = { sort: 'password' }
    localStorage.clear()
    expect(make().state.value).toEqual({ key: 'name', desc: false })
  })

  it('keeps an ascending choice on a descending default in the URL', async () => {
    const s = make({ defaultDesc: true })
    s.sortBy('name')
    await nextTick()
    expect(route.query).toEqual({ sort: 'name', dir: 'asc' })
  })
})
