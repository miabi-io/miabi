import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { infoApi } from '@/api/info'
import { useAuthStore } from '@/stores/auth'
import type { MaintenanceLevel, MaintenanceNotice } from '@/api/maintenance'

// The gate answers every API call, so this only decides what the console shows while it is up.
export const useMaintenanceStore = defineStore('maintenance', () => {
  const notice = ref<MaintenanceNotice | null>(null)
  const loaded = ref(false)

  const active = computed(() => notice.value?.status === 'active' ? notice.value : null)
  const upcoming = computed(() => notice.value?.status === 'upcoming' ? notice.value : null)
  const exempt = computed(() => useAuthStore().isAdmin)
  const lockedOut = computed(() => active.value?.level === 'full' && !exempt.value)
  const readOnly = computed(() => active.value?.level === 'read_only' && !exempt.value)

  let inflight: Promise<void> | null = null
  function refresh(): Promise<void> {
    if (inflight) return inflight
    inflight = infoApi.get()
      .then((res) => {
        notice.value = res.data.data.maintenance ?? null
        loaded.value = true
      })
      .catch(() => {})
      .finally(() => { inflight = null })
    return inflight
  }

  // A 503 from the gate is authoritative even before /info has been read.
  function gated(level: MaintenanceLevel, message: string) {
    if (active.value?.level !== level || active.value.message !== message) {
      notice.value = { level, message, status: 'active', starts_at: active.value?.starts_at ?? new Date().toISOString(), ends_at: active.value?.ends_at }
    }
    void refresh()
  }

  let timer: ReturnType<typeof setInterval> | null = null
  function watch(intervalMs = 60_000) {
    void refresh()
    if (timer) return
    timer = setInterval(() => { void refresh() }, intervalMs)
  }

  return { notice, loaded, active, upcoming, lockedOut, readOnly, refresh, gated, watch }
})
