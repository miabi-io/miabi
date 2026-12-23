<script setup lang="ts">
// Shared by the app and stack env editors so the key-immutable, secret-never-returned rules stay identical.
import { nextTick, ref, watch } from 'vue'
import { useDirtyGuard } from '@/composables/useModal'
import AppModal from '@/components/AppModal.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import GenerateButton from '@/components/GenerateButton.vue'
import SecretPicker from '@/components/SecretPicker.vue'

const props = defineProps<{
  open: boolean
  // Key being updated, or null when adding. Also the "is this an edit?" signal.
  editingKey: string | null
  // Seed values; a secret's value arrives blank because the API never returns it.
  initial: { key: string; value: string; secret: boolean }
  saving: boolean
  // Empty when the change takes effect immediately.
  applyNote?: string
}>()

const emit = defineEmits<{
  close: []
  save: [value: { key: string; value: string; secret: boolean }]
}>()

const secretRefHint = '${{ secrets.NAME }}'
const form = ref({ key: '', value: '', secret: false })

const confirmDiscard = ref(false)
const showSecretPicker = ref(false)
const valueInput = ref<HTMLTextAreaElement | null>(null)

// Inserted at the caret so a reference can sit inside a larger value such as a connection URL.
async function insertSecretRef(name: string) {
  if (!name) return
  const ref = `\${{ secrets.${name} }}`
  const el = valueInput.value
  const v = form.value.value
  const start = el?.selectionStart ?? v.length
  const end = el?.selectionEnd ?? v.length
  form.value.value = v.slice(0, start) + ref + v.slice(end)
  showSecretPicker.value = false
  await nextTick()
  el?.focus()
  el?.setSelectionRange(start + ref.length, start + ref.length)
}

watch(
  () => props.open,
  async (open) => {
    if (!open) return
    form.value = { ...props.initial }
    showSecretPicker.value = false
    await nextTick()
    resetDirty()
  },
  { immediate: true },
)

const { dirty, reset: resetDirty } = useDirtyGuard(() => form.value)

function requestClose() {
  if (props.saving) return
  if (dirty.value) {
    confirmDiscard.value = true
    return
  }
  emit('close')
}

function discard() {
  confirmDiscard.value = false
  emit('close')
}


function submit() {
  const key = form.value.key.trim()
  if (!key) return
  emit('save', { key, value: form.value.value, secret: form.value.secret })
}
</script>

<template>
  <Teleport to="body">
    <AppModal v-if="open" max-width="480px" :escapable="!confirmDiscard" @close="requestClose">
        <div class="modal-header">
          <h3 id="envvar-form-title">{{ editingKey ? $t('envVar.updateVariable') : $t('envVar.addVariable') }}</h3>
          <button class="btn-icon btn-icon-muted" :aria-label="$t('shell.close')" data-modal-skip-focus @click="requestClose">
            <span class="mdi mdi-close"></span>
          </button>
        </div>
        <form @submit.prevent="submit">
          <div class="modal-body">
            <div class="form-group">
              <label class="form-label">{{ $t('envVar.key') }}</label>
              <input
                v-model="form.key"
                class="form-input mono-input"
                :readonly="!!editingKey"
                spellcheck="false"
                autocapitalize="off"
                autocomplete="off"
                placeholder="DATABASE_URL"
                required
                :autofocus="!editingKey"
              />
              <p v-if="editingKey" class="form-hint">{{ $t('envVar.theKeyCanTBe') }}</p>
            </div>
            <div class="form-group">
              <label class="form-label">
                {{ $t('envVar.value') }}
                <span v-if="editingKey && form.secret" class="text-muted">{{ $t('envVar.reEnterHint') }}</span>
                <!-- Only for a secret value: generating a plaintext config value would be nonsense. -->
                <GenerateButton v-if="form.secret" :label="$t('envVar.generateLabel')"
                  @generated="form.value = $event" />
                <button v-else type="button" class="btn btn-ghost btn-sm insert-ref" :aria-expanded="showSecretPicker"
                  @click="showSecretPicker = !showSecretPicker">
                  <span class="mdi mdi-key-variant"></span>{{ $t('envVar.insertSecretRef') }}
                </button>
              </label>
              <div v-if="showSecretPicker && !form.secret" class="secret-ref-picker">
                <SecretPicker model-value="" :label="$t('envVar.insertSecretRef')" @update:model-value="insertSecretRef" />
              </div>
              <textarea
                ref="valueInput"
                v-model="form.value"
                class="form-input mono-input"
                rows="3"
                spellcheck="false"
                :placeholder="form.secret ? 'super-secret-value' : $t('envVar.valuePlaceholder', { ref: secretRefHint })"
              ></textarea>
            </div>
            <label class="checkbox-label" style="margin-bottom: 0">
              <input v-model="form.secret" type="checkbox" />
              <span><span class="mdi mdi-lock-outline"></span> {{ $t('envVar.secretHint') }}</span>
            </label>
            <p class="form-hint">
              <i18n-t keypath="envVar.refHint" tag="span"><template #ref><code>{{ secretRefHint }}</code></template></i18n-t>{{ applyNote ? ` ${applyNote}` : '' }}
            </p>
          </div>
          <div class="modal-footer">
            <button type="button" class="btn btn-secondary" @click="requestClose">{{ $t('action.cancel') }}</button>
            <button type="submit" class="btn btn-primary" :disabled="saving || !form.key.trim()">
              {{ saving ? $t('action.saving') : editingKey ? $t('envVar.update') : $t('envVar.addVariable') }}
            </button>
          </div>
        </form>
    </AppModal>

    <ConfirmDialog
      :open="confirmDiscard"
      :title="$t('confirm.title.discardChanges')"
      :message="$t('confirm.message.envVarModal.thisVariableHasUnsaved')"
      :confirm-label="$t('action.discard')"
      cancel-label="Keep editing"
      variant="danger"
      @confirm="discard"
      @cancel="confirmDiscard = false"
    />
  </Teleport>
</template>

<style scoped>
.form-hint { font-size: 12px; color: var(--text-muted); margin-top: 4px; }
.form-hint code { background: var(--bg-tertiary); padding: 1px 6px; border-radius: 4px; font-size: 12px; color: var(--text-secondary); }
.text-muted { color: var(--text-muted); font-weight: 400; }
.mono-input { font-family: 'JetBrains Mono', monospace; font-size: 13px; }
.insert-ref { margin-left: 6px; font-weight: 400; }
.secret-ref-picker { margin-bottom: 8px; }
</style>
