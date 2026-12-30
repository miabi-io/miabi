<script setup lang="ts">
import type { GeoIPCredit } from '@/api/analytics'

defineProps<{ credit?: GeoIPCredit }>()
</script>

<template>
  <p v-if="credit" class="geo-credit">
    <i18n-t keypath="analytics.geoipCredit" tag="span">
      <template #source>
        <a v-if="credit.url" :href="credit.url" target="_blank" rel="noopener noreferrer">{{ credit.origin }}</a>
        <template v-else>{{ credit.origin }}</template>
      </template>
    </i18n-t>
  </p>
</template>

<style scoped>
.geo-credit { margin: 10px 0 0; font-size: 11px; color: var(--text-muted); overflow-wrap: anywhere; }
.geo-credit a { color: inherit; text-decoration: underline; }
.geo-credit a:hover { color: var(--primary-600); }
</style>
