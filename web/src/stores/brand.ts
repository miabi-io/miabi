import { defineStore } from 'pinia'
import { computed, ref, watch } from 'vue'
import { authApi } from '@/api/auth'
import type { Brand } from '@/api/types'
import { i18n, label } from '@/i18n'

// A dark background hides the coloured mark's navy nodes, so Miabi's own fallback turns white there.
export function themedLogo(b: Brand, dark: boolean): string {
  return (dark && b.logo_dark_url?.trim()) || b.logo_url?.trim() || (dark ? '/brand/miabi-mark-white.svg' : '/brand/miabi-mark.svg')
}

// The public auth status carries a brand only under a white_label licence.
export const useBrandStore = defineStore('brand', () => {
  const brand = ref<Brand>({})
  const page = ref<string | undefined>()
  const pageKey = ref<string | undefined>()
  let loading: Promise<void> | null = null

  const name = computed(() => brand.value.name?.trim() ?? '')
  // The sidebar is dark in both themes, so it prefers the dark-background logo.
  const sidebarLogo = computed(() => brand.value.logo_dark_url?.trim() || brand.value.logo_url?.trim() || '')

  function set(b?: Brand) {
    brand.value = b ?? {}
  }

  // Uploaded images reach the console only as the resolved URLs status hands out.
  function load(force = false): Promise<void> {
    if (!loading || force) {
      loading = authApi
        .status()
        .then((res) => set(res.data.data?.brand))
        .catch(() => {
          loading = null
        })
    }
    return loading
  }

  // The suffix follows the brand, including when the brand arrives after the first navigation.
  function setTitle(base?: string, key?: string) {
    page.value = base
    pageKey.value = key
  }

  watch([page, pageKey, name, () => i18n.global.locale.value], ([p, k, n]) => {
    const suffix = n || 'Miabi'
    const title = p && k ? label(k, p) : p
    document.title = title ? `${title} — ${suffix}` : suffix
  }, { flush: 'sync' })

  // Repointed, not replaced, so clearing the brand favicon restores Miabi's; a stale type makes browsers skip one.
  const originalIcons = new Map<HTMLLinkElement, { href: string; type: string | null }>()

  watch(() => brand.value.favicon_url, (url) => {
    document.querySelectorAll<HTMLLinkElement>('link[rel~="icon"], link[rel="apple-touch-icon"]').forEach((link) => {
      if (!originalIcons.has(link)) {
        originalIcons.set(link, { href: link.getAttribute('href') ?? '', type: link.getAttribute('type') })
      }
      const original = originalIcons.get(link)!
      link.setAttribute('href', url || original.href)
      if (url || original.type === null) link.removeAttribute('type')
      else link.setAttribute('type', original.type)
    })
  })

  return { brand, name, sidebarLogo, set, load, setTitle }
})
