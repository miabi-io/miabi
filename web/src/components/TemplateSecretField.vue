<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { useWorkspaceStore } from '@/stores/workspace'
import { secretApi } from '@/api/secrets'
import SecretPicker from '@/components/SecretPicker.vue'
import GenerateButton from '@/components/GenerateButton.vue'

/** v-model is a workspace secret name; newValue is null when picking an existing secret, else the value to create it with. */
const props = withDefaults(
  defineProps<{
    modelValue?: string
    newValue?: string | null
    label: string
    suggestedName?: string
  }>(),
  { modelValue: '', newValue: null, suggestedName: '' },
)
const emit = defineEmits<{
  (e: 'update:modelValue', v: string): void
  (e: 'update:newValue', v: string | null): void
}>()

const ws = useWorkspaceStore()
type Mode = 'existing' | 'create'
const mode = ref<Mode>('existing')
const selected = ref('')
const name = ref(props.suggestedName)
const value = ref('')

function emitCurrent() {
  emit('update:modelValue', mode.value === 'existing' ? selected.value : name.value.trim())
  emit('update:newValue', mode.value === 'create' ? value.value : null)
}
watch([mode, selected, name, value], emitCurrent)

// The template's suggested secret is preselected when it already exists, else offered as the name to create.
onMounted(async () => {
  const suggested = props.suggestedName
  if (!suggested || !ws.currentWorkspaceId) return
  try {
    const found = (await secretApi.list(ws.currentWorkspaceId, suggested, 0, 20)).data.data ?? []
    if (found.some((s) => s.name === suggested)) selected.value = suggested
    else mode.value = 'create'
  } catch {
    mode.value = 'create'
  }
})
</script>

<template>
  <div>
    <div class="tabs source-tabs">
      <button type="button" class="tab" :class="{ active: mode === 'existing' }" @click="mode = 'existing'">{{ $t('credentialField.useASecret') }}</button>
      <button type="button" class="tab" :class="{ active: mode === 'create' }" @click="mode = 'create'">{{ $t('templateSecret.createSecret') }}</button>
    </div>

    <SecretPicker v-if="mode === 'existing'" v-model="selected" :label="label" default-ownership="unmanaged" />
    <div v-else class="create-grid">
      <input v-model="name" class="form-input" :placeholder="$t('templateSecret.secretName')" :aria-label="$t('templateSecret.secretName')" autocomplete="off" />
      <div class="value-row">
        <input v-model="value" type="password" class="form-input" :placeholder="$t('templateSecret.secretValue')" :aria-label="$t('templateSecret.secretValue')" autocomplete="new-password" />
        <GenerateButton :label="$t('credentialField.generateFor', { label })" @generated="value = $event" />
      </div>
    </div>
    <p class="form-hint">{{ mode === 'create' ? $t('templateSecret.createdOnInstall') : $t('templateSecret.referenced') }}</p>
  </div>
</template>

<style scoped>
.source-tabs { margin-bottom: 10px; }
.create-grid { display: grid; gap: 8px; }
.value-row { display: flex; align-items: center; gap: 6px; }
.value-row .form-input { flex: 1; min-width: 0; }
.form-hint { margin: 6px 0 0; font-size: 12px; color: var(--text-muted); }
</style>
