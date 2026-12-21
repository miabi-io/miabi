// Shared display helpers for stored TLS certificates.
import type { Certificate, Domain } from '@/api/types'

// Re-exported so its callers keep one import while the formatting follows the language.
export { fmtDate } from './datetime'

export function daysLeft(c: Certificate): number {
  return Math.floor((new Date(c.not_after).getTime() - Date.now()) / 86400000)
}

// expiryBadge maps the remaining validity to a badge class + label.
export function expiryBadge(c: Certificate): { cls: string; text: string } {
  const d = daysLeft(c)
  if (d < 0) return { cls: 'badge-danger', text: 'expired' }
  if (d <= 14) return { cls: 'badge-danger', text: `${d}d left` }
  if (d <= 30) return { cls: 'badge-warning', text: `${d}d left` }
  return { cls: 'badge-success', text: `${d}d left` }
}

export function certificateNames(c: Certificate): string[] {
  return [c.common_name, ...(c.dns_names ?? [])].filter(Boolean)
}

// A wildcard covers exactly one label, as the gateway matches it.
export function namesCover(names: string[], host: string): boolean {
  const h = host.trim().toLowerCase().replace(/\.$/, '')
  return names.some((raw) => {
    const n = raw.trim().toLowerCase()
    if (n === h) return true
    if (!n.startsWith('*.')) return false
    const i = h.indexOf('.')
    return i > 0 && h.slice(i + 1) === n.slice(2)
  })
}

function coveringDomain(host: string, domains: Domain[]): Domain | null {
  const h = host.trim().toLowerCase()
  let best: Domain | null = null
  for (const d of domains) {
    const n = d.name.toLowerCase()
    if ((h === n || h.endsWith('.' + n)) && (!best || n.length > best.name.length)) best = d
  }
  return best
}

// Mirrors the server's rule for an ACME route without a provider: one domain certificate covering every host, or none.
export function inheritedCertificate(hosts: string[], domains: Domain[], certs: Certificate[]): { cert: Certificate; domain: string } | null {
  let id: number | null = null
  let from = ''
  for (const h of hosts.filter((x) => x.trim())) {
    const d = coveringDomain(h, domains)
    if (!d?.certificate_id || (id !== null && id !== d.certificate_id)) return null
    id = d.certificate_id
    from = d.name
  }
  const cert = certs.find((c) => c.id === id)
  if (!cert || !hosts.filter((x) => x.trim()).every((h) => namesCover(certificateNames(cert), h))) return null
  return { cert, domain: from }
}
