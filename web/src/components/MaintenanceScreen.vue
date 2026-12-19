<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { useMaintenanceStore } from '@/stores/maintenance'
import type { MaintenanceNotice } from '@/api/maintenance'

// With preview set it renders inline, so the admin form shows users exactly this screen.
const props = defineProps<{ preview?: MaintenanceNotice }>()

const { t, d } = useI18n()
const auth = useAuthStore()
const maintenance = useMaintenanceStore()
const checking = ref(false)

const notice = computed(() => props.preview ?? maintenance.active)
const message = computed(() => notice.value?.message || t('maintenance.screen.defaultMessage'))

async function check() {
  checking.value = true
  try {
    await maintenance.refresh()
    if (!maintenance.lockedOut) window.location.reload()
  } finally {
    checking.value = false
  }
}

function signOut() {
  auth.logout()
  window.location.href = '/login'
}

let timer: ReturnType<typeof setInterval> | null = null
onMounted(() => {
  if (!props.preview) timer = setInterval(check, 30_000)
})
onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
})
</script>

<template>
  <div v-if="notice" :class="preview ? 'mt-preview' : 'mt-overlay'" role="alert" aria-live="assertive">
    <div class="mt-card">
      <span class="mdi mdi-wrench-clock mt-icon" aria-hidden="true"></span>
      <h1 class="mt-title">{{ t('maintenance.screen.title') }}</h1>
      <p class="mt-message">{{ message }}</p>
      <p v-if="notice.ends_at" class="mt-eta">
        {{ t('maintenance.screen.expected', { time: d(new Date(notice.ends_at), 'datetime') }) }}
      </p>
      <div v-if="!preview" class="mt-actions">
        <button class="btn btn-primary" :disabled="checking" @click="check">
          <span class="mdi" :class="checking ? 'mdi-loading mdi-spin' : 'mdi-refresh'"></span>
          {{ t('maintenance.screen.checkAgain') }}
        </button>
        <button v-if="auth.isAuthenticated" class="btn btn-ghost" @click="signOut">{{ t('shell.menu.signOut') }}</button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.mt-overlay {
  position: fixed;
  inset: 0;
  z-index: 2000;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  background: var(--bg-primary);
}

.mt-preview {
  display: flex;
  justify-content: center;
  padding: 24px 16px;
  border: 1px dashed var(--border-secondary);
  border-radius: 8px;
  background: var(--bg-primary);
}

.mt-card {
  max-width: 480px;
  text-align: center;
}

.mt-icon {
  font-size: 48px;
  color: var(--text-muted);
}

.mt-title {
  margin: 12px 0 8px;
  font-size: 22px;
}

.mt-message {
  margin: 0;
  white-space: pre-line;
  color: var(--text-secondary);
}

.mt-eta {
  margin: 12px 0 0;
  font-size: 13px;
  color: var(--text-muted);
}

.mt-actions {
  display: flex;
  justify-content: center;
  gap: 8px;
  margin-top: 20px;
}
</style>
