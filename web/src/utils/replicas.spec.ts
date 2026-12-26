import { describe, expect, it } from 'vitest'
import { replicaCounts } from './replicas'

describe('replicaCounts', () => {
  it('covers a container app only when it has several replicas', () => {
    expect(replicaCounts({ runtime_kind: 'container', replicas: 3, running_replicas: 2, desired_replicas: 3 }))
      .toEqual({ running: 2, desired: 3, degraded: true })
    expect(replicaCounts({ runtime_kind: 'container', replicas: 1 })).toBeNull()
  })

  it('reports running over desired, degraded when short', () => {
    expect(replicaCounts({ runtime_kind: 'service', replicas: 3, running_replicas: 2, desired_replicas: 3 }))
      .toEqual({ running: 2, desired: 3, degraded: true })
    expect(replicaCounts({ runtime_kind: 'service', replicas: 2, running_replicas: 2, desired_replicas: 2 }))
      .toEqual({ running: 2, desired: 2, degraded: false })
  })

  it('falls back to the configured count when the swarm could not be asked', () => {
    expect(replicaCounts({ runtime_kind: 'service', replicas: 2 })).toEqual({ running: null, desired: 2, degraded: false })
  })
})
