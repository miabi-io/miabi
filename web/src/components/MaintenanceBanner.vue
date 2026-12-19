<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { useMaintenanceStore } from '@/stores/maintenance'
import AnnouncementBannerItem from './AnnouncementBannerItem.vue'

const { t, d } = useI18n()
const router = useRouter()
const auth = useAuthStore()
const maintenance = useMaintenanceStore()

function when(iso?: string | null): string {
  return iso ? d(new Date(iso), 'datetime') : ''
}

const banner = computed(() => {
  const a = maintenance.active
  if (a && auth.isAdmin) {
    const parts = [t(a.level === 'full' ? 'maintenance.banner.adminFull' : 'maintenance.banner.adminReadOnly')]
    if (a.ends_at) parts.push(t('maintenance.banner.until', { time: when(a.ends_at) }))
    return { severity: 'warning' as const, title: t('maintenance.banner.adminTitle'), body: parts.join(' '), manage: true }
  }
  if (a && a.level === 'read_only') {
    const parts = [a.message || t('maintenance.banner.readOnlyBody')]
    if (a.ends_at) parts.push(t('maintenance.banner.until', { time: when(a.ends_at) }))
    return { severity: 'warning' as const, title: t('maintenance.banner.readOnlyTitle'), body: parts.join(' '), manage: false }
  }
  const u = maintenance.upcoming
  if (u) {
    const key = u.level === 'full' ? 'maintenance.banner.upcomingFull' : 'maintenance.banner.upcomingReadOnly'
    const parts = [t(key, { start: when(u.starts_at) })]
    if (u.ends_at) parts.push(t('maintenance.banner.until', { time: when(u.ends_at) }))
    if (u.message) parts.push(u.message)
    return { severity: 'info' as const, title: t('maintenance.banner.upcomingTitle'), body: parts.join(' '), manage: auth.isAdmin }
  }
  return null
})
</script>

<template>
  <AnnouncementBannerItem
    v-if="banner"
    :severity="banner.severity"
    :title="banner.title"
    :body="banner.body"
    :has-action="banner.manage"
    :action-text="t('maintenance.banner.manage')"
    @follow="router.push('/admin/maintenance')"
  />
</template>
