<script setup lang="ts">
import type { ListSorter } from '@/composables/useListSort'

defineProps<{ sorter: Pick<ListSorter, 'sortBy' | 'sortIcon' | 'ariaSort'>; column: string; label: string; align?: 'right' }>()
</script>

<template>
  <th :aria-sort="sorter.ariaSort(column)" :class="{ 'text-right': align === 'right' }">
    <button type="button" class="sort-btn" @click="sorter.sortBy(column)">
      {{ label }} <span class="mdi" :class="sorter.sortIcon(column)" aria-hidden="true"></span>
    </button>
  </th>
</template>
