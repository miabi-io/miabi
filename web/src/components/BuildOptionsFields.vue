<script setup lang="ts">
// Copyright (c) 2026 Jonas Kaninda.
//
// This file is part of Miabi.
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.
//
// SPDX-License-Identifier: AGPL-3.0-or-later
import { useI18n } from 'vue-i18n'
import type { BuildMethod } from '@/api/types'

export interface BuildArgRow { key: string; value: string }
export interface BuildOptions {
  source_path: string
  dockerfile: string
  build_target: string
  build_args: BuildArgRow[]
}

const props = defineProps<{ method: BuildMethod; disabled?: boolean }>()
const opts = defineModel<BuildOptions>({ required: true })
const { t } = useI18n()

const secretRef = '${{ secrets.NAME }}'

function patch(p: Partial<BuildOptions>) {
  opts.value = { ...opts.value, ...p }
}
function addArg() {
  patch({ build_args: [...opts.value.build_args, { key: '', value: '' }] })
}
function removeArg(i: number) {
  patch({ build_args: opts.value.build_args.filter((_, idx) => idx !== i) })
}
function updateArg(i: number, p: Partial<BuildArgRow>) {
  patch({ build_args: opts.value.build_args.map((a, idx) => (idx === i ? { ...a, ...p } : a)) })
}
</script>

<template>
  <div class="form-group">
    <label class="form-label">{{ t('buildOptions.sourcePath') }} <span class="text-muted">{{ t('apps.form.optional') }}</span></label>
    <input
      :value="opts.source_path" class="form-input mono" placeholder="services/web" :disabled="props.disabled"
      @input="patch({ source_path: ($event.target as HTMLInputElement).value })"
    />
    <p class="form-hint">{{ t('buildOptions.sourcePathHint') }}</p>
  </div>
  <details v-if="props.method !== 'buildpack'" class="build-advanced" :open="!!(opts.dockerfile || opts.build_target || opts.build_args.length)">
    <summary>{{ t('buildOptions.dockerfileOptions') }}</summary>
    <div class="form-row">
      <div class="form-group" style="flex: 2">
        <label class="form-label">{{ t('buildOptions.dockerfile') }} <span class="text-muted">{{ t('apps.form.optional') }}</span></label>
        <input
          :value="opts.dockerfile" class="form-input mono" placeholder="Dockerfile" :disabled="props.disabled"
          @input="patch({ dockerfile: ($event.target as HTMLInputElement).value })"
        />
        <p class="form-hint">{{ t('buildOptions.dockerfileHint') }}</p>
      </div>
      <div class="form-group" style="flex: 1">
        <label class="form-label">{{ t('buildOptions.target') }} <span class="text-muted">{{ t('apps.form.optional') }}</span></label>
        <input
          :value="opts.build_target" class="form-input mono" placeholder="runtime" :disabled="props.disabled"
          @input="patch({ build_target: ($event.target as HTMLInputElement).value })"
        />
        <p class="form-hint">{{ t('buildOptions.targetHint') }}</p>
      </div>
    </div>
    <div class="form-group">
      <label class="form-label">{{ t('buildOptions.buildArgs') }} <span class="text-muted">{{ t('apps.form.optional') }}</span></label>
      <div v-for="(a, i) in opts.build_args" :key="i" class="build-arg-row">
        <input
          :value="a.key" class="form-input mono build-arg-key" placeholder="NAME" :aria-label="t('buildOptions.argName')" :disabled="props.disabled"
          @input="updateArg(i, { key: ($event.target as HTMLInputElement).value })"
        />
        <input
          :value="a.value" class="form-input mono build-arg-value" :aria-label="t('buildOptions.argValue')" :disabled="props.disabled"
          @input="updateArg(i, { value: ($event.target as HTMLInputElement).value })"
        />
        <button
          v-if="!props.disabled" type="button" class="btn-icon btn-icon-danger" :title="t('action.delete')" :aria-label="t('action.delete')"
          @click="removeArg(i)"
        ><span class="mdi mdi-delete-outline"></span></button>
      </div>
      <button v-if="!props.disabled" type="button" class="btn btn-ghost btn-sm" @click="addArg"><span class="mdi mdi-plus"></span>{{ t('buildOptions.addArg') }}</button>
      <p class="form-hint">
        <i18n-t keypath="buildOptions.buildArgsHint" tag="span">
          <template #ref><code>{{ secretRef }}</code></template>
          <template #mount><code>RUN --mount=type=secret,id=NAME</code></template>
        </i18n-t>
      </p>
    </div>
  </details>
</template>

<style scoped>
.build-advanced { margin: 4px 0 12px; }
.build-advanced summary { cursor: pointer; font-size: 13px; font-weight: 500; color: var(--text-secondary, var(--text-muted)); margin-bottom: 10px; }
.build-arg-row { display: flex; align-items: center; gap: 8px; margin-bottom: 8px; flex-wrap: wrap; }
.build-arg-key { flex: 0 1 200px; }
.build-arg-value { flex: 1 1 220px; }
.mono { font-family: var(--font-mono, monospace); }
</style>
