<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { MAX_PINS, usePinStore } from '@/stores/pins'
import { useNotificationStore } from '@/stores/notification'
import type { PinKind } from '@/api/pins'

const props = defineProps<{ kind: PinKind; id: number; name: string }>()
const { t } = useI18n()
const pins = usePinStore()
const notify = useNotificationStore()
const pinned = computed(() => pins.isPinned(props.kind, props.id))
const blocked = computed(() => !pinned.value && pins.full)

async function toggle() {
  if (blocked.value) {
    notify.info(t('pins.limitTitle', { max: MAX_PINS }))
    return
  }
  try {
    await pins.toggle(props.kind, props.id, props.name)
  } catch (e) {
    notify.apiError(e, t('pins.failed'))
  }
}
</script>

<template>
  <button
    type="button"
    class="pin-btn"
    :class="{ 'is-pinned': pinned }"
    :aria-pressed="pinned"
    :aria-disabled="blocked"
    :aria-label="pinned ? t('pins.unpin', { name }) : t('pins.pin', { name })"
    :title="blocked ? t('pins.limitTitle', { max: MAX_PINS }) : pinned ? t('pins.unpinTitle') : t('pins.pinTitle')"
    @click.stop="toggle"
  >
    <span class="mdi" :class="pinned ? 'mdi-pin' : 'mdi-pin-outline'" aria-hidden="true"></span>
  </button>
</template>
