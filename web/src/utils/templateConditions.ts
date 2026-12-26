import type { TemplateManifest, AppCondition } from '@/api/marketplace'

// Mirrors manifest.Condition.Met so the form previews what an install creates.
export function conditionMet(when: AppCondition | undefined, inputs: Record<string, string>): boolean {
  if (!when) return true
  const v = (inputs[when.input] ?? '').trim()
  if (when.equals) return v === when.equals
  if (when.in?.length) return when.in.includes(v)
  return v === 'true'
}

export interface ActiveParts {
  apps: Set<string>
  volumes: Set<string>
  configs: Set<string>
  databases: Set<string>
  jobs: Set<string>
}

// Mirrors manifest.Active: resources used only by disabled applications are skipped too.
export function activeParts(m: TemplateManifest, inputs: Record<string, string>): ActiveParts {
  const apps = m.applications ?? []
  const off = new Set(apps.filter((a) => !conditionMet(a.when, inputs)).map((a) => a.name))
  const liveJobs = (m.jobs ?? []).filter((j) => !off.has(j.app) && conditionMet(j.when, inputs))
  const used = (kind: 'volume' | 'config', name: string) => {
    const mounters = apps.filter((a) => (a.mounts ?? []).some((mt) => mt[kind] === name))
    return mounters.length === 0 || mounters.some((a) => !off.has(a.name))
  }
  const volumes = new Set((m.volumes ?? []).map((v) => v.name).filter((n) => used('volume', n)))
  const configs = new Set((m.configs ?? []).map((c) => c.name).filter((n) => used('config', n)))
  const databases = new Set(
    (m.databases ?? [])
      .map((d) => d.name)
      .filter((name) => {
        const token = `.databases.${name}.`
        const refs: { text: string; live: boolean }[] = []
        for (const v of Object.values(m.stack?.env ?? {})) refs.push({ text: v, live: true })
        for (const a of apps) for (const v of Object.values(a.env ?? {})) refs.push({ text: v, live: !off.has(a.name) })
        for (const j of m.jobs ?? []) for (const v of Object.values(j.env ?? {})) refs.push({ text: v, live: liveJobs.includes(j) })
        for (const c of m.configs ?? []) for (const v of Object.values(c.files ?? {})) refs.push({ text: v, live: configs.has(c.name) })
        const hits = refs.filter((r) => r.text.includes(token))
        return hits.length === 0 || hits.some((r) => r.live)
      }),
  )
  return {
    apps: new Set(apps.filter((a) => !off.has(a.name)).map((a) => a.name)),
    volumes, configs, databases,
    jobs: new Set(liveJobs.map((j) => j.name)),
  }
}
