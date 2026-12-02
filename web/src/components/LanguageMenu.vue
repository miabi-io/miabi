<script setup lang="ts">
import { computed, ref } from 'vue'
import { LANGUAGES, type LanguageCode } from '@/i18n/languages'
import { useLanguageStore } from '@/stores/language'

const language = useLanguageStore()
const expanded = ref(false)

const currentLabel = computed(() => LANGUAGES.find((l) => l.code === language.current)?.label ?? language.current)

async function choose(code: LanguageCode) {
  if (language.device !== code) await language.set(code)
  expanded.value = false
}

async function useAccount() {
  await language.clearDevice()
  expanded.value = false
}
</script>

<template>
  <div class="lang-row">
    <!-- "Language" stays in English beside the translation: someone stuck in an unreadable language still finds it. -->
    <button class="lang-toggle" type="button" :aria-expanded="expanded" @click.stop="expanded = !expanded">
      <span class="lang-toggle-label">
        <span class="mdi mdi-translate"></span>
        {{ $t('shell.language.label') }}<span v-if="$t('shell.language.label') !== 'Language'" class="lang-en" lang="en"> · Language</span>
      </span>
      <span class="lang-current">
        {{ currentLabel }}
        <span class="mdi mdi-chevron-down" :class="{ open: expanded }"></span>
      </span>
    </button>

    <div v-if="expanded" class="lang-panel" @click.stop>
      <div class="lang-list" role="radiogroup" :aria-label="$t('shell.language.label')">
        <button
          v-for="l in LANGUAGES"
          :key="l.code"
          class="lang-item"
          :class="{ active: l.code === language.current }"
          type="button"
          role="radio"
          :aria-checked="l.code === language.current"
          @click="choose(l.code)"
        >
          <span class="lang-names">
            <span :lang="l.code">{{ l.label }}</span>
            <span v-if="l.label !== l.english" class="lang-english" lang="en">{{ l.english }}</span>
          </span>
          <span class="mdi mdi-check" :class="{ hidden: l.code !== language.current }"></span>
        </button>
      </div>
      <div class="lang-foot">
        <p class="lang-note">{{ $t('shell.language.deviceOnly') }}</p>
        <button v-if="language.device" class="lang-reset" type="button" @click="useAccount">
          <span class="mdi mdi-restore"></span>{{ $t('shell.language.useAccount') }}
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.lang-toggle {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  padding: 10px 16px;
  border: 0;
  background: transparent;
  cursor: pointer;
  text-align: left;
}
.lang-toggle:hover {
  background: var(--bg-hover);
}
.lang-toggle-label {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  font-weight: 500;
  color: var(--text-muted);
  white-space: nowrap;
}
.lang-en {
  font-weight: 400;
}
.lang-current {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  font-size: 13px;
  color: var(--text-primary);
  white-space: nowrap;
}
.lang-current .mdi {
  color: var(--text-tertiary);
  transition: transform var(--transition);
}
.lang-current .mdi.open {
  transform: rotate(180deg);
}

.lang-panel {
  border-top: 1px solid var(--border-primary);
  background: var(--bg-secondary);
}
.lang-list {
  max-height: min(260px, 40vh);
  overflow-y: auto;
  padding: 4px;
}
.lang-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
  padding: 6px 12px;
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text-secondary, var(--text-primary));
  font-size: 13px;
  text-align: left;
  cursor: pointer;
}
.lang-item:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}
.lang-item.active {
  color: var(--text-primary);
  font-weight: 600;
}
.lang-names {
  display: flex;
  flex-direction: column;
  gap: 1px;
}
.lang-english {
  font-size: 11px;
  font-weight: 400;
  color: var(--text-muted);
}
.lang-item .mdi {
  font-size: 15px;
  color: var(--primary-600);
}
.lang-item .mdi.hidden {
  visibility: hidden;
}

.lang-foot {
  padding: 6px 16px 10px;
}
.lang-note {
  margin: 0;
  font-size: 11px;
  color: var(--text-muted);
}
.lang-reset {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 6px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--primary-600);
  font-size: 12px;
  cursor: pointer;
}
.lang-reset:hover {
  text-decoration: underline;
}
</style>
