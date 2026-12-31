<script setup lang="ts">
import { computed } from 'vue'
import { NAvatar } from 'naive-ui'
import { resourceUrl } from '../api/app-config'
const props = withDefaults(
  defineProps<{ name?: string; src?: string; size?: number; group?: boolean }>(),
  { name: '', size: 44 },
)
const imageUrl = computed(() => resourceUrl(props.src))
const initials = computed(() => props.name.slice(0, 2) || '聊')
const palette = [
  'var(--avatar-1)',
  'var(--avatar-2)',
  'var(--avatar-3)',
  'var(--avatar-4)',
  'var(--avatar-5)',
]
const color = computed(
  () => palette[[...props.name].reduce((sum, c) => sum + c.charCodeAt(0), 0) % palette.length],
)
</script>
<template>
  <n-avatar
    :size="size"
    :src="imageUrl"
    :img-props="{ alt: name ? `${name}的头像` : '头像' }"
    :style="{
      background: color,
      color: 'var(--primary-soft-text)',
      borderRadius: group ? '14px' : '15px',
      flexShrink: 0,
      fontWeight: 600,
    }"
  >
    <template v-if="!imageUrl" #default>{{ initials }}</template>
    <template #fallback>{{ initials }}</template>
  </n-avatar>
</template>
