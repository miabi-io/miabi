<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref } from 'vue'

const props = withDefaults(
  defineProps<{
    // Each item describes one option of the field.
    items: { label: string; description: string }[]
    title?: string
    placement?: 'top' | 'bottom'
    align?: 'start' | 'end'
  }>(),
  { placement: 'bottom', align: 'start' },
)

const GAP = 6
const MARGIN = 8

const open = ref(false)
const root = ref<HTMLElement | null>(null)
const pop = ref<HTMLElement | null>(null)
const pos = ref<Record<string, string>>({})

function onDocClick(e: MouseEvent) {
  const t = e.target as Node
  if (root.value?.contains(t) || pop.value?.contains(t)) return
  close()
}
// Window capture runs before a modal's document capture, so Escape closes only the card, not the modal under it.
function onKey(e: KeyboardEvent) {
  if (e.key !== 'Escape') return
  e.stopPropagation()
  e.preventDefault()
  close()
}

// Fixed to the viewport and teleported, so a card or modal with overflow hidden cannot clip it.
async function place() {
  const btn = root.value
  if (!btn) return
  const r = btn.getBoundingClientRect()
  const width = Math.min(300, window.innerWidth * 0.8)
  let left = props.align === 'end' ? r.right - width : r.left
  left = Math.max(MARGIN, Math.min(left, window.innerWidth - width - MARGIN))
  pos.value = { left: `${left}px`, width: `${width}px`, top: '0px', visibility: 'hidden' }
  await nextTick()
  const h = pop.value?.offsetHeight ?? 0
  const below = window.innerHeight - r.bottom - GAP
  const above = r.top - GAP
  const up = props.placement === 'top' ? above >= h || above >= below : below < h && above > below
  const top = up ? Math.max(MARGIN, r.top - GAP - h) : r.bottom + GAP
  pos.value = { left: `${left}px`, width: `${width}px`, top: `${top}px` }
}

function toggle() {
  open.value ? close() : openPopover()
}
function openPopover() {
  open.value = true
  void place()
  document.addEventListener('click', onDocClick, true)
  window.addEventListener('keydown', onKey, true)
  window.addEventListener('scroll', close, true)
  window.addEventListener('resize', close)
}
function close() {
  open.value = false
  document.removeEventListener('click', onDocClick, true)
  window.removeEventListener('keydown', onKey, true)
  window.removeEventListener('scroll', close, true)
  window.removeEventListener('resize', close)
}

onBeforeUnmount(close)
</script>

<template>
  <span ref="root" class="field-info">
    <button
      type="button"
      class="info-btn"
      :class="{ active: open }"
      :title="title || 'What do these mean?'"
      :aria-label="title || 'What do these mean?'"
      :aria-expanded="open"
      @click.stop="toggle"
    >
      <span class="mdi mdi-information-outline"></span>
    </button>
    <Teleport to="body">
      <Transition name="info-fade">
        <div v-if="open" ref="pop" class="info-pop" :style="pos" @click.stop>
          <div v-for="it in items" :key="it.label" class="info-row">
            <span class="info-label">{{ it.label }}</span>
            <span class="info-desc">{{ it.description }}</span>
          </div>
        </div>
      </Transition>
    </Teleport>
  </span>
</template>

<style scoped>
.field-info {
  position: relative;
  display: inline-flex;
  vertical-align: middle;
}
.info-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 18px;
  height: 18px;
  padding: 0;
  border: none;
  border-radius: 50%;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  transition: color 0.12s, background 0.12s;
}
.info-btn:hover,
.info-btn.active {
  color: var(--primary-600);
  background: var(--primary-50);
}
.info-btn .mdi {
  font-size: 16px;
}
.info-pop {
  position: fixed;
  /* Above stacked modals (1100), below toasts (2000). */
  z-index: 1200;
  max-width: 80vw;
  padding: 12px 14px;
  background: var(--bg-primary);
  border: 1px solid var(--border-primary);
  border-radius: var(--radius);
  box-shadow: var(--shadow-lg, var(--shadow-md));
  text-align: left;
  white-space: normal;
}
.info-row {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.info-row + .info-row {
  margin-top: 10px;
  padding-top: 10px;
  border-top: 1px solid var(--border-secondary);
}
.info-label {
  font-size: 12px;
  font-weight: 700;
  color: var(--text-primary);
}
.info-desc {
  font-size: 12px;
  line-height: 1.45;
  color: var(--text-secondary);
}

.info-fade-enter-active,
.info-fade-leave-active {
  transition: opacity 0.12s ease, transform 0.12s ease;
}
.info-fade-enter-from,
.info-fade-leave-to {
  opacity: 0;
  transform: translateY(-4px);
}
</style>
