<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useReleaseUpdateStore } from '@/stores/releaseUpdate'

const { t } = useI18n()
const release = useReleaseUpdateStore()
</script>

<template>
  <a v-if="release.available && release.info" :href="release.info.release_url" target="_blank" rel="noopener noreferrer"
    class="release-chip" :class="{ 'release-chip-security': release.info.security }"
    :title="t('releaseUpdate.chipTitle', { latest: release.info.latest_version, current: release.info.current_version })">
    <span class="mdi" :class="release.info.security ? 'mdi-shield-alert-outline' : 'mdi-arrow-up-bold-circle-outline'"></span>
    <span class="release-chip-text">{{ release.info.security ? t('releaseUpdate.chipSecurity') : t('releaseUpdate.chip') }}</span>
  </a>
</template>

<style scoped>
.release-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 10px;
  border-radius: 999px;
  border: 1px solid var(--success-500, #16a34a);
  background: var(--success-50, rgba(22, 163, 74, 0.08));
  color: var(--success-500, #16a34a);
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
  text-decoration: none;
}
.release-chip:hover { text-decoration: none; filter: brightness(0.95); }
.release-chip .mdi { font-size: 15px; }
.release-chip-security {
  border-color: var(--danger-500, #dc2626);
  background: var(--danger-50, rgba(220, 38, 38, 0.08));
  color: var(--danger-500, #dc2626);
}
@media (max-width: 639px) {
  .release-chip-text { display: none; }
  .release-chip { padding: 3px 6px; }
}
</style>
