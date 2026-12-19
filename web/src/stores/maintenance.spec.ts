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

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

const auth = { isAdmin: false }
const info = vi.fn()

vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/api/info', () => ({ infoApi: { get: () => info() } }))

import { useMaintenanceStore } from './maintenance'

const reply = (maintenance: unknown) => Promise.resolve({ data: { data: { maintenance } } })
const window = (level: string, status = 'active') => ({ level, status, message: '', starts_at: '2026-12-19T10:00:00Z' })

describe('maintenance store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    info.mockReset()
    auth.isAdmin = false
  })

  it('locks a user out of full maintenance', async () => {
    info.mockReturnValue(reply(window('full')))
    const s = useMaintenanceStore()
    await s.refresh()
    expect(s.lockedOut).toBe(true)
    expect(s.readOnly).toBe(false)
  })

  it('leaves a platform admin in', async () => {
    auth.isAdmin = true
    info.mockReturnValue(reply(window('full')))
    const s = useMaintenanceStore()
    await s.refresh()
    expect(s.active?.level).toBe('full')
    expect(s.lockedOut).toBe(false)
  })

  it('makes a user read-only during read-only maintenance', async () => {
    info.mockReturnValue(reply(window('read_only')))
    const s = useMaintenanceStore()
    await s.refresh()
    expect(s.readOnly).toBe(true)
    expect(s.lockedOut).toBe(false)
  })

  it('treats an upcoming window as a notice only', async () => {
    info.mockReturnValue(reply(window('full', 'upcoming')))
    const s = useMaintenanceStore()
    await s.refresh()
    expect(s.upcoming?.level).toBe('full')
    expect(s.lockedOut).toBe(false)
  })

  it('takes the gate at its word before /info answers', () => {
    info.mockReturnValue(new Promise(() => {}))
    const s = useMaintenanceStore()
    s.gated('read_only', 'Back at noon')
    expect(s.readOnly).toBe(true)
    expect(s.active?.message).toBe('Back at noon')
  })
})
