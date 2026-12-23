<script setup lang="ts">
import { computed } from 'vue'
import { useReleaseUpdateStore } from '@/stores/releaseUpdate'

const props = withDefaults(defineProps<{ securityOnly?: boolean }>(), { securityOnly: false })
const release = useReleaseUpdateStore()
const show = computed(() => (props.securityOnly ? release.security : release.available))
</script>

<template>
  <!-- It links to the release notes and never upgrades anything on its own. -->
  <div v-if="show && release.info" class="update-banner" :class="{ 'update-banner-security': release.info.security }" role="status">
    <span class="mdi update-banner-icon" :class="release.info.security ? 'mdi-shield-alert-outline' : 'mdi-arrow-up-bold-circle-outline'"></span>
    <span class="update-banner-text">
      <span v-if="release.info.security" class="badge badge-danger update-banner-tag">{{ $t('adminLayout.securityRelease') }}</span>
      <i18n-t keypath="releaseUpdate.banner" tag="span">
        <template #latest><strong>Miabi {{ release.info.latest_version }}</strong></template>
        <template #current>{{ release.info.current_version }}</template>
      </i18n-t>
    </span>
    <a :href="release.info.release_url" target="_blank" rel="noopener noreferrer" class="update-banner-cta">{{ $t('adminLayout.releaseNotes') }}</a>
  </div>
</template>

<style scoped>
.update-banner {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 16px;
  margin-bottom: 20px;
  border-radius: 10px;
  border: 1px solid var(--success-500, #16a34a);
  background: var(--success-50, rgba(22, 163, 74, 0.08));
  color: var(--text-secondary, var(--text-muted));
  font-size: 13px;
  line-height: 1.45;
}

[data-theme="dark"] .update-banner {
  border: 1px solid var(--success-800, #16a34a4c);
}

.update-banner-icon {
  font-size: 20px;
  flex-shrink: 0;
  color: var(--success-500, #16a34a);
}

.update-banner-text strong {
  color: var(--text-primary);
  font-weight: 600;
}

.update-banner-cta {
  margin-left: auto;
  white-space: nowrap;
  font-weight: 600;
  text-decoration: none;
  color: var(--success-500, #16a34a);
}

.update-banner-cta:hover {
  text-decoration: underline;
}

.update-banner-security {
  border-color: var(--danger-500, #dc2626);
  background: var(--danger-50, rgba(220, 38, 38, 0.08));
}

[data-theme="dark"] .update-banner-security {
  border-color: var(--danger-800, #dc26264c);
}

.update-banner-security .update-banner-icon,
.update-banner-security .update-banner-cta {
  color: var(--danger-500, #dc2626);
}

.update-banner-tag {
  margin-right: 6px;
}

@media (max-width: 639px) {
  .update-banner {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 8px 12px;
    padding: 10px;
    margin-left: 2px;
    margin-right: 2px;
  }

  .update-banner-icon {
    grid-column: 1;
    grid-row: 1;
    align-self: start;
    margin-top: 2px;
  }

  .update-banner-text {
    grid-column: 2;
    grid-row: 1;
  }

  .update-banner-cta {
    grid-column: 2;
    grid-row: 2;
    margin-left: 0;
    align-self: start;
  }
}
</style>
