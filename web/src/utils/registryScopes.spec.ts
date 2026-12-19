import { describe, it, expect } from 'vitest'
import { visibleScopes, withRegistryLevel } from './registryScopes'

describe('registry scopes', () => {
  it('adds the chosen level to the general scopes, or nothing for None', () => {
    expect(withRegistryLevel(['read'], 'registry_write')).toEqual(['read', 'registry_write'])
    expect(withRegistryLevel(['read'], '')).toEqual(['read'])
  })

  it('shows only the highest registry scope a key carries', () => {
    expect(visibleScopes(['registry_read', 'registry_write'])).toEqual(['registry_write'])
    expect(visibleScopes(['read', 'registry_read', 'registry_delete'])).toEqual(['read', 'registry_delete'])
    expect(visibleScopes([])).toEqual(['read'])
  })
})
