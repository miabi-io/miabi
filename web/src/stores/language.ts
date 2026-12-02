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

import { defineStore } from 'pinia'
import { ref } from 'vue'
import { setLanguage } from '@/i18n'
import { DEFAULT_LANGUAGE, resolveLanguage, type LanguageCode } from '@/i18n/languages'

const STORAGE_KEY = 'miabi_language'
const DEVICE_KEY = 'miabi_language_device'

// AUTO is the account value meaning "follow each browser's language".
export const AUTO = 'auto' as const

// browserLanguage is the first browser preference we ship.
export function browserLanguage(tags: readonly string[] = navigator.languages ?? []): LanguageCode {
  for (const tag of tags) {
    const code = resolveLanguage(tag)
    // resolveLanguage answers English for anything unshipped, so an unknown first tag would win.
    if (code !== DEFAULT_LANGUAGE || /^en\b/i.test(tag)) return code
  }
  return DEFAULT_LANGUAGE
}

// A device pick beats the account so a shared account (a demo) cannot impose one visitor's choice on the rest.
export function effectiveLanguage(
  device: LanguageCode | null,
  account: string | null | undefined,
  tags?: readonly string[],
): LanguageCode {
  if (device) return device
  if (account && account !== AUTO) return resolveLanguage(account)
  return browserLanguage(tags)
}

// queryLanguage reads ?lang=: a code to pin this device, null to clear the pin, undefined when absent or unusable.
export function queryLanguage(raw: unknown): LanguageCode | null | undefined {
  if (typeof raw !== 'string') return undefined
  const tag = raw.trim().toLowerCase()
  if (tag === AUTO || tag === 'reset') return null
  const code = resolveLanguage(tag)
  // An unshipped tag would otherwise pin English.
  if (code === DEFAULT_LANGUAGE && !/^en\b/.test(tag)) return undefined
  return code
}

function readDevice(): LanguageCode | null {
  const v = localStorage.getItem(DEVICE_KEY)
  return v ? resolveLanguage(v) : null
}

export const useLanguageStore = defineStore('language', () => {
  const device = ref<LanguageCode | null>(readDevice())
  // Unknown until the profile loads; the cached effective language covers first paint meanwhile.
  let account: string | null | undefined
  const cached = localStorage.getItem(STORAGE_KEY)
  const current = ref<LanguageCode>(device.value ?? (cached ? resolveLanguage(cached) : browserLanguage()))

  // Serialised: init's slower catalogue load would otherwise land after, and undo, a ?lang= pick.
  let queue: Promise<void> = Promise.resolve()
  // Caches what setLanguage reports: a catalogue that fails to load stays on the previous language.
  function apply(code: LanguageCode): Promise<void> {
    queue = queue.then(async () => {
      const effective = await setLanguage(code)
      current.value = effective
      localStorage.setItem(STORAGE_KEY, effective)
    })
    return queue
  }

  function refresh() {
    return apply(effectiveLanguage(device.value, account))
  }

  // set pins a language on this browser only; the account is untouched.
  async function set(code: LanguageCode) {
    device.value = code
    localStorage.setItem(DEVICE_KEY, code)
    await apply(code)
  }

  async function clearDevice() {
    device.value = null
    localStorage.removeItem(DEVICE_KEY)
    await refresh()
  }

  // adopt records the account's language once the profile is known.
  async function adopt(server: string | null | undefined) {
    account = server ?? AUTO
    await refresh()
  }

  async function init() {
    await apply(current.value)
  }

  return { current, device, set, clearDevice, adopt, init }
})
