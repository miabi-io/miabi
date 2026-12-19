import { describe, it, expect } from 'vitest'
import { displayImageRef } from './imageRef'

const host = 'registry.example.com'

describe('displayImageRef', () => {
  it('shows the workspace name instead of the stored ws_<id> namespace', () => {
    expect(displayImageRef(`${host}/ws_16/ci-web:abc123`, host, 16, 'demo')).toBe(`${host}/demo/ci-web:abc123`)
    expect(displayImageRef(`${host}/ws_16/team/api@sha256:00`, host, 16, 'demo')).toBe(`${host}/demo/team/api@sha256:00`)
  })

  it('leaves another workspace id alone, so ws_1 never matches ws_16', () => {
    expect(displayImageRef(`${host}/ws_1/web:1`, host, 16, 'demo')).toBe(`${host}/ws_1/web:1`)
    expect(displayImageRef(`${host}/ws_16/web:1`, host, 1, 'demo')).toBe(`${host}/ws_16/web:1`)
  })

  it('leaves refs from other registries and already-named refs as they are', () => {
    expect(displayImageRef('other.io/ws_16/web:1', host, 16, 'demo')).toBe('other.io/ws_16/web:1')
    expect(displayImageRef('nginx:1.27', host, 16, 'demo')).toBe('nginx:1.27')
    expect(displayImageRef(`${host}/demo/web:1`, host, 16, 'demo')).toBe(`${host}/demo/web:1`)
  })

  it('rewrites every ref inside event messages and log lines', () => {
    expect(displayImageRef(`Deployed release v2 (${host}/ws_16/web:2)`, host, 16, 'demo')).toBe(`Deployed release v2 (${host}/demo/web:2)`)
    expect(displayImageRef(`retag ${host}/ws_16/a:1 as ${host}/ws_16/a:v1`, host, 16, 'demo')).toBe(`retag ${host}/demo/a:1 as ${host}/demo/a:v1`)
  })

  it('returns the ref untouched until the host and workspace are known', () => {
    expect(displayImageRef(`${host}/ws_16/web:1`, '', 16, 'demo')).toBe(`${host}/ws_16/web:1`)
    expect(displayImageRef(`${host}/ws_16/web:1`, host, null, '')).toBe(`${host}/ws_16/web:1`)
    expect(displayImageRef(undefined, host, 16, 'demo')).toBe('')
  })
})
