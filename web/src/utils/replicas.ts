interface ReplicaCounts {
  runtime_kind?: string
  replicas?: number
  running_replicas?: number
  desired_replicas?: number
}

/** Null for a single container. Running is null when the nodes could not be asked, so the badge shows the configured count alone. */
export function replicaCounts(app: ReplicaCounts): { running: number | null; desired: number; degraded: boolean } | null {
  const desired = app.desired_replicas ?? app.replicas ?? 1
  if (app.runtime_kind !== 'service' && desired <= 1) return null
  const running = app.running_replicas ?? null
  return { running, desired, degraded: running !== null && running < desired }
}
