import type { BuildArgRow, BuildOptions } from '@/components/BuildOptionsFields.vue'
import type { Application, BuildMethod } from '@/api/types'

export function emptyBuildOptions(): BuildOptions {
  return { source_path: '', dockerfile: '', build_target: '', build_args: [] }
}

export function buildOptionsOf(app: Application): BuildOptions {
  return {
    source_path: app.source_path || '',
    dockerfile: app.dockerfile || '',
    build_target: app.build_target || '',
    build_args: Object.entries(app.build_args || {})
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([key, value]) => ({ key, value })),
  }
}

/** Rows without a name are dropped; the Dockerfile fields are cleared for a buildpack build, which the server refuses them on. */
export function buildOptionsInput(o: BuildOptions, method: BuildMethod) {
  const dockerfileBuild = method !== 'buildpack'
  const args: Record<string, string> = {}
  for (const a of dockerfileBuild ? o.build_args : ([] as BuildArgRow[])) {
    if (a.key.trim()) args[a.key.trim()] = a.value
  }
  return {
    source_path: o.source_path.trim(),
    dockerfile: dockerfileBuild ? o.dockerfile.trim() : '',
    build_target: dockerfileBuild ? o.build_target.trim() : '',
    build_args: args,
  }
}
