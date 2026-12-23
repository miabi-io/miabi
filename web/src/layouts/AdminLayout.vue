<script setup lang="ts">
import { computed, onMounted, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { useWorkspaceStore } from '@/stores/workspace'
import { useLicenseStore } from '@/stores/license'
import { useBrandStore } from '@/stores/brand'
import { useElevationStore } from '@/stores/elevation'
import AnnouncementBanner from '@/components/AnnouncementBanner.vue'
import SuspensionBanner from '@/components/SuspensionBanner.vue'
import MaintenanceBanner from '@/components/MaintenanceBanner.vue'
import ConsoleShell from './ConsoleShell.vue'
import { adminNavSections } from '@/data/adminNav'
import { ADMIN_HOME } from '@/data/console'
import ReleaseBanner from '@/components/ReleaseBanner.vue'
import { useReleaseUpdateStore } from '@/stores/releaseUpdate'

// No no-workspace empty state: gating on a workspace locked a fresh install's operator out of admin, licence included.
const route = useRoute()
const auth = useAuthStore()
const ws = useWorkspaceStore()
const { t } = useI18n()
const release = useReleaseUpdateStore()
const license = useLicenseStore()
const brand = useBrandStore()

const licenseBanner = computed(() => {
  const w = license.warnings
  if (w.includes('node_allowance_read_only')) {
    return { level: 'danger', text: t('adminLayout.license.nodeAllowanceReadOnly') }
  }
  if (w.includes('license_expired')) {
    return { level: 'danger', text: t('adminLayout.license.expired') }
  }
  if (w.includes('license_grace')) {
    return { level: 'warning', text: t('adminLayout.license.grace') }
  }
  if (w.includes('over_node_allowance')) {
    return { level: 'warning', text: t('adminLayout.license.overNodeAllowance') }
  }
  if (w.includes('nearing_expiry')) {
    return { level: 'warning', text: t('adminLayout.license.expiringSoon') }
  }
  return null
})

// A background tab names its console so an admin returning does not act on the wrong one.
function applyTitlePrefix() {
  const base = route.meta.title as string | undefined
  brand.setTitle(base ? `Admin · ${base}` : 'Admin')
}
watch(() => route.fullPath, applyTitlePrefix)

onMounted(async () => {
  if (!auth.user || !auth.user.preferences) await auth.fetchUser()
  license.load().catch(() => { })
  void release.load()
  applyTitlePrefix()
  // The switcher lists workspaces as the way out, but nothing in this console is gated on there being any.
  ws.fetchWorkspaces().catch(() => { })
})
onBeforeUnmount(() => {
  // Leaving the console hands the title back to the router's own handling.
  brand.setTitle(route.meta.title as string | undefined)
})

const router = useRouter()
const elevation = useElevationStore()
const unlockedUntil = computed(() => {
  const st = elevation.state
  if (!st?.expires_at) return ''
  return new Date(st.expires_at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
})

// Locking leaves the console: every admin page needs the unlock it just dropped.
async function lockConsole() {
  await elevation.lock()
  await router.push({ name: 'dashboard' })
}
</script>

<template>
  <ConsoleShell :sections="adminNavSections" console="admin" section-state-key="mb_admin_nav_sections"
    :home="ADMIN_HOME">
    <template #banners>
      <MaintenanceBanner />
      <SuspensionBanner />
      <AnnouncementBanner />

      <div v-if="elevation.state?.active" class="unlock-banner" :class="{ 'unlock-banner-warn': elevation.expiringSoon }">
        <span class="mdi" :class="elevation.expiringSoon ? 'mdi-timer-sand' : 'mdi-lock-open-variant-outline'"></span>
        <span>{{ elevation.expiringSoon ? $t('adminUnlock.expiringSoon') : $t('adminUnlock.unlockedUntil', { time: unlockedUntil }) }}</span>
        <button v-if="elevation.expiringSoon" class="btn btn-sm btn-secondary" @click="elevation.requestUnlock()">{{ $t('adminUnlock.extend') }}</button>
        <button class="btn btn-sm btn-ghost" @click="lockConsole">{{ $t('adminUnlock.lockNow') }}</button>
      </div>

      <router-link v-if="licenseBanner" to="/admin/license" class="license-banner"
        :class="`license-banner-${licenseBanner.level}`">
        <span class="mdi mdi-alert-outline"></span>
        <span>{{ licenseBanner.text }}</span>
        <span class="license-banner-cta">{{ $t('plans.manageLicense') }}</span>
      </router-link>

      <ReleaseBanner />
    </template>

    <router-view />
  </ConsoleShell>
</template>

<style scoped>
.license-banner {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 16px;
  margin-bottom: 20px;
  border-radius: 8px;
  border: 1px solid;
  font-size: 13px;
  font-weight: 500;
  text-decoration: none;
}

.license-banner .mdi {
  font-size: 18px;
  flex-shrink: 0;
}

.license-banner-cta {
  margin-left: auto;
  white-space: nowrap;
  font-weight: 600;
  opacity: 0.85;
}

.license-banner-warning {
  background: var(--warning-bg, rgba(245, 158, 11, 0.12));
  border-color: var(--warning, #d97706);
  color: var(--warning, #b45309);
}

.license-banner-danger {
  background: var(--danger-bg, rgba(239, 68, 68, 0.12));
  border-color: var(--danger, #dc2626);
  color: var(--danger, #b91c1c);
}

.unlock-banner {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 16px;
  font-size: 13px;
  color: var(--text-muted);
  border-bottom: 1px solid var(--border-primary);
}
.unlock-banner-warn {
  color: var(--text-primary);
  background: var(--warning-bg, rgba(245, 158, 11, 0.12));
}
</style>
