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

import { describe, it, expect } from 'vitest'
import { effectiveLanguage, browserLanguage, queryLanguage } from './language'

describe('effectiveLanguage', () => {
  it('lets a device pick beat the account', () => {
    expect(effectiveLanguage('fr', 'ja', ['de'])).toBe('fr')
  })

  it('takes an explicit account language over the browser', () => {
    expect(effectiveLanguage(null, 'ja', ['fr-FR'])).toBe('ja')
  })

  it('follows the browser when the account is automatic or unknown', () => {
    expect(effectiveLanguage(null, 'auto', ['fr-FR'])).toBe('fr')
    expect(effectiveLanguage(null, undefined, ['de-DE'])).toBe('de')
    expect(effectiveLanguage(null, '', ['es'])).toBe('es')
  })
})

describe('queryLanguage', () => {
  it('pins a shipped language from any tag form', () => {
    expect(queryLanguage('fr')).toBe('fr')
    expect(queryLanguage('FR-ca')).toBe('fr')
    expect(queryLanguage('en')).toBe('en')
    expect(queryLanguage('zh-TW')).toBe('zh-tw')
  })

  it('clears the pin for auto or reset', () => {
    expect(queryLanguage('auto')).toBeNull()
    expect(queryLanguage('reset')).toBeNull()
  })

  it('ignores a missing or unshipped value rather than pinning English', () => {
    expect(queryLanguage(undefined)).toBeUndefined()
    expect(queryLanguage(['fr'])).toBeUndefined()
    expect(queryLanguage('nl')).toBeUndefined()
  })
})

describe('browserLanguage', () => {
  it('takes the first preference we ship', () => {
    expect(browserLanguage(['fr-CA', 'en-US'])).toBe('fr')
    expect(browserLanguage(['en-GB', 'fr'])).toBe('en')
  })

  it('skips languages we do not ship rather than letting the first tag win', () => {
    expect(browserLanguage(['nl-NL', 'fr-FR'])).toBe('fr')
  })

  it('falls back to English for an empty or entirely unknown list', () => {
    expect(browserLanguage([])).toBe('en')
    expect(browserLanguage(['nl', 'sv'])).toBe('en')
  })
})
