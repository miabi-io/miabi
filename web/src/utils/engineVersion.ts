// Mirrors docker.MinEngineVersion (Go), the CI engine-matrix floor; warn here before enforcement lands.
export const MIN_ENGINE_VERSION = '25.0'
export const MIN_PODMAN_VERSION = '6.0'

export function engineBelow(version: string | undefined, min: string): boolean {
  const major = parseInt(version ?? '', 10)
  return !isNaN(major) && major < parseInt(min, 10)
}
