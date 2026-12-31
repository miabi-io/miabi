<script setup lang="ts">
import type { GeoIPCredit } from '@/api/analytics'

defineProps<{ credit: GeoIPCredit }>()
</script>

<template>
  <component
    :is="credit.url ? 'a' : 'span'"
    v-bind="credit.url ? { href: credit.url, target: '_blank', rel: 'noopener noreferrer' } : { role: 'img' }"
    class="geo-credit-icon"
    :title="$t('analytics.geoipCredit', { source: credit.origin })"
    :aria-label="$t('analytics.geoipCredit', { source: credit.origin })"
  ><span class="mdi mdi-information-outline" aria-hidden="true"></span></component>
</template>

<style scoped>
.geo-credit-icon { margin-left: 4px; font-size: 14px; font-weight: 400; color: var(--text-muted); text-decoration: none; }
a.geo-credit-icon:hover { color: var(--primary-600); }
</style>
