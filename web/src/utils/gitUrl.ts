const REPO_URL = /^(?:https?:\/\/[^/\s]+\/[^/\s]+\/[^/\s]+\S*|git@[^:\s]+:[^/\s]+\/[^/\s]+\S*|ssh:\/\/\S+\/\S+)$/

/** looksLikeRepoUrl rejects half-typed input like `https://github.com/acme`. */
export function looksLikeRepoUrl(url: string): boolean {
  return REPO_URL.test(url.trim())
}

const DEFAULT_PORTS: Record<string, string> = { https: '443', http: '80', ssh: '22', git: '9418' }
const SCP_URL = /^(?:[^@/]+@)?([^:/]+):([^/].*)$/

/** gitUrlKey mirrors the server's matching key: case-insensitive host, no `.git`, https and ssh kept apart. */
export function gitUrlKey(raw: string): string {
  const s = raw.trim()
  if (!s) return ''
  let scheme: string, host: string, path: string
  if (!s.includes('://')) {
    const m = s.match(SCP_URL)
    if (!m) return ''
    scheme = 'ssh'
    host = m[1].toLowerCase()
    path = '/' + m[2]
  } else {
    let u: URL
    try {
      u = new URL(s)
    } catch {
      return ''
    }
    scheme = u.protocol.replace(':', '').toLowerCase()
    host = u.hostname.toLowerCase()
    if (u.port && u.port !== DEFAULT_PORTS[scheme]) host += ':' + u.port
    path = u.pathname
  }
  path = path.replace(/\/+$/, '').replace(/\.git$/i, '').replace(/\/+$/, '')
  return `${scheme}://${host}${path}`
}
