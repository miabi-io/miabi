export function isolationBadge(info: { state: string; cluster_enabled?: boolean } | null): { cls: string; label: string } {
  if (!info) return { cls: '', label: '…' }
  if (info.state === 'applied') return { cls: 'badge-success', label: 'On' }
  if (info.state === 'waiting') return { cls: 'badge-warning', label: 'Waiting for a gateway' }
  if (info.state !== 'off') return { cls: 'badge-warning', label: 'On, not applied' }
  return info.cluster_enabled ? { cls: 'badge-warning', label: 'Pending' } : { cls: '', label: 'Off' }
}
