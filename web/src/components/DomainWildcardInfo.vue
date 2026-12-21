<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import FieldInfo from '@/components/FieldInfo.vue'

withDefaults(defineProps<{ placement?: 'top' | 'bottom'; align?: 'start' | 'end' }>(), { placement: 'bottom', align: 'start' })

const { t } = useI18n()
const items = computed(() =>
  (['does', 'doesNot', 'off'] as const).map((k) => ({
    label: t(`domains.wildcardInfo.${k}.label`),
    description: t(`domains.wildcardInfo.${k}.description`),
  })),
)
</script>

<template>
  <FieldInfo :items="items" :title="t('domains.wildcardInfo.title')" :placement="placement" :align="align" />
</template>
