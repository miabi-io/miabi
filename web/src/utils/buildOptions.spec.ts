import { describe, expect, it } from 'vitest'
import { buildOptionsInput, buildOptionsOf } from './buildOptions'
import type { Application } from '@/api/types'

describe('buildOptions', () => {
  it('round-trips an app', () => {
    const app = { source_path: 'services/web', dockerfile: 'deploy/Dockerfile', build_target: 'runtime', build_args: { B: '2', A: '1' } } as unknown as Application
    const o = buildOptionsOf(app)
    expect(o.build_args.map((a) => a.key)).toEqual(['A', 'B'])
    expect(buildOptionsInput(o, 'dockerfile')).toEqual({
      source_path: 'services/web', dockerfile: 'deploy/Dockerfile', build_target: 'runtime', build_args: { A: '1', B: '2' },
    })
  })

  it('drops unnamed rows and trims', () => {
    const input = buildOptionsInput({ source_path: ' api ', dockerfile: '', build_target: '', build_args: [{ key: ' X ', value: 'y' }, { key: '', value: 'z' }] }, 'auto')
    expect(input).toEqual({ source_path: 'api', dockerfile: '', build_target: '', build_args: { X: 'y' } })
  })

  it('clears Dockerfile options for a buildpack build but keeps the path', () => {
    const input = buildOptionsInput({ source_path: 'api', dockerfile: 'D', build_target: 't', build_args: [{ key: 'X', value: 'y' }] }, 'buildpack')
    expect(input).toEqual({ source_path: 'api', dockerfile: '', build_target: '', build_args: {} })
  })
})
