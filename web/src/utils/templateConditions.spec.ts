import { describe, it, expect } from 'vitest'
import { activeParts, conditionMet } from './templateConditions'
import type { TemplateManifest } from '@/api/marketplace'

const m: TemplateManifest = {
  metadata: { name: 'posta', displayName: 'Posta', version: '1.0.0' },
  inputs: [{ key: 'worker_mode', type: 'select', options: ['dedicated', 'embedded'] }],
  databases: [{ name: 'db', engine: 'postgres' }, { name: 'queue', engine: 'redis' }],
  volumes: [{ name: 'data' }, { name: 'spool' }],
  configs: [{ name: 'worker', files: { 'w.yaml': 'q: {{ .databases.queue.uri }}' } }],
  stack: { env: { DB: '{{ .databases.db.uri }}' } },
  applications: [
    { name: 'server', image: 'posta', mounts: [{ volume: 'data', path: '/data' }] },
    {
      name: 'worker',
      image: 'posta',
      when: { input: 'worker_mode', equals: 'dedicated' },
      mounts: [{ volume: 'spool', path: '/spool' }, { config: 'worker', path: '/etc/w' }],
    },
  ],
}

describe('templateConditions', () => {
  it('evaluates conditions like the server', () => {
    expect(conditionMet(undefined, {})).toBe(true)
    expect(conditionMet({ input: 'x' }, { x: 'true' })).toBe(true)
    expect(conditionMet({ input: 'x' }, { x: 'false' })).toBe(false)
    expect(conditionMet({ input: 'x', in: ['a', 'b'] }, { x: 'b' })).toBe(true)
  })

  it('skips resources only a disabled app uses', () => {
    const on = activeParts(m, { worker_mode: 'dedicated' })
    expect([...on.apps]).toEqual(['server', 'worker'])
    const off = activeParts(m, { worker_mode: 'embedded' })
    expect([...off.apps]).toEqual(['server'])
    expect([...off.volumes]).toEqual(['data'])
    expect([...off.configs]).toEqual([])
    expect([...off.databases]).toEqual(['db'])
  })

  it('skips jobs that are off or whose app is, and what only they use', () => {
    const withJobs: TemplateManifest = {
      ...m,
      databases: [...(m.databases ?? []), { name: 'reports', engine: 'postgres' }],
      jobs: [
        { name: 'migrate', app: 'server', runPolicy: 'beforeRelease' },
        { name: 'drain', app: 'worker', schedule: '@daily' },
        { name: 'report', app: 'server', schedule: '@daily', when: { input: 'reports' }, env: { DB: '{{ .databases.reports.uri }}' } },
      ],
    }
    const off = activeParts(withJobs, { worker_mode: 'embedded' })
    expect([...off.jobs]).toEqual(['migrate'])
    expect([...off.databases]).toEqual(['db'])
    const on = activeParts(withJobs, { worker_mode: 'dedicated', reports: 'true' })
    expect([...on.jobs]).toEqual(['migrate', 'drain', 'report'])
    expect([...on.databases]).toEqual(['db', 'queue', 'reports'])
  })
})
