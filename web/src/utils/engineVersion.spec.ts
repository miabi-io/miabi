import { describe, expect, it } from 'vitest'
import { engineBelow, MIN_ENGINE_VERSION, MIN_PODMAN_VERSION } from './engineVersion'

describe('engineBelow', () => {
  it('compares each engine with its own floor', () => {
    expect(engineBelow('5.8.1', MIN_PODMAN_VERSION)).toBe(true)
    expect(engineBelow('6.0.0', MIN_PODMAN_VERSION)).toBe(false)
    expect(engineBelow('24.0.9', MIN_ENGINE_VERSION)).toBe(true)
    expect(engineBelow('25.0.0', MIN_ENGINE_VERSION)).toBe(false)
  })

  it('does not warn about a version it cannot read', () => {
    expect(engineBelow(undefined, MIN_PODMAN_VERSION)).toBe(false)
    expect(engineBelow('dev', MIN_PODMAN_VERSION)).toBe(false)
  })
})
