import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { adminApi } from '@/api/admin'
import type { UpdateInfo } from '@/api/types'

// The server only refreshes its cache daily, so an hour between reads is plenty.
const REFRESH_MS = 60 * 60 * 1000

export const useReleaseUpdateStore = defineStore('releaseUpdate', () => {
  const info = ref<UpdateInfo | null>(null)
  const available = computed(() => info.value?.update_available === true)
  const security = computed(() => available.value && info.value?.security === true)

  let loadedAt = 0
  let inflight: Promise<void> | null = null
  function load(): Promise<void> {
    if (inflight) return inflight
    if (Date.now() - loadedAt < REFRESH_MS) return Promise.resolve()
    inflight = adminApi.getUpdate()
      .then((res) => { info.value = res.data.data; loadedAt = Date.now() })
      .catch(() => { })
      .finally(() => { inflight = null })
    return inflight
  }

  return { info, available, security, load }
})
