<script setup lang="ts">
import { computed, watch } from 'vue'
import { usePinStore } from '@/stores/pins'
import type { PinKind } from '@/api/pins'

const props = defineProps<{ workspaceId: number | null }>()
const pins = usePinStore()
watch(() => props.workspaceId, (id) => { void pins.load(id) }, { immediate: true })

const ROUTES: Record<PinKind, { path: string; icon: string }> = {
  application: { path: '/apps', icon: 'mdi-cube-outline' },
  database: { path: '/databases', icon: 'mdi-database-outline' },
  volume: { path: '/volumes', icon: 'mdi-harddisk' },
  stack: { path: '/stacks', icon: 'mdi-layers-outline' },
}
const items = computed(() => pins.pins.filter((p) => p.name).map((p) => ({
  key: `${p.kind}:${p.resource_id}`,
  to: `${ROUTES[p.kind].path}/${p.resource_id}`,
  icon: ROUTES[p.kind].icon,
  label: p.display_name || p.name,
  kind: p.kind,
})))
</script>

<template>
  <div v-if="items.length" class="card pinned-strip">
    <div class="card-header">
      <h2><span class="mdi mdi-pin" aria-hidden="true"></span> {{ $t('pins.dashboardTitle') }}</h2>
    </div>
    <div class="pinned-list">
      <router-link v-for="i in items" :key="i.key" :to="i.to" class="pinned-chip" :title="$t(`pins.kind.${i.kind}`)">
        <span class="mdi" :class="i.icon" aria-hidden="true"></span>
        <span class="pinned-label">{{ i.label }}</span>
      </router-link>
    </div>
  </div>
</template>

<style scoped>
.pinned-strip { margin-bottom: 20px; }
.pinned-list { display: flex; flex-wrap: wrap; gap: 8px; padding: 16px 24px; }
.pinned-chip {
  display: inline-flex; align-items: center; gap: 6px; max-width: 240px;
  padding: 6px 12px; border: 1px solid var(--border-primary); border-radius: 999px;
  color: var(--text-primary); text-decoration: none; font-size: 13px;
}
.pinned-chip:hover { border-color: var(--primary-500); color: var(--primary-600); }
.pinned-label { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
