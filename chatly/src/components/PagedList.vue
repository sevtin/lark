<script setup lang="ts" generic="K extends PageEndpoint">
import { watch } from 'vue'
import { NButton, NEmpty, NAlert, NSpin } from 'naive-ui'
import { loadPage, type PageEndpoint, type PageItem, type PageQuery } from '../api/pages'
import { useCursorPagination } from '../composables/useCursorPagination'
import VirtualCollection from './VirtualCollection.vue'
const props = withDefaults(
  defineProps<{
    endpoint: K
    itemKey: (item: PageItem<K>) => string
    query?: PageQuery<K>
    refresh?: number
    active?: boolean
    fill?: boolean
  }>(),
  { active: true },
)
defineSlots<{ default?(props: { item: PageItem<K> }): unknown }>()
const pages = useCursorPagination<PageItem<K>>(
  (cursor) => loadPage(props.endpoint, props.query, cursor),
  (item) => props.itemKey(item),
)
const { items, busy, error, more, loaded } = pages
watch(
  () => `${props.endpoint}:${JSON.stringify(props.query)}:${props.refresh}`,
  () => {
    pages.reset()
    if (props.active) void pages.load()
  },
  { immediate: true },
)
watch(
  () => props.active,
  (active) => {
    if (active && !loaded.value) void pages.load()
  },
)
defineExpose({ reload: pages.reload })
</script>
<template>
  <div class="paged-list" :class="{ 'paged-list-fill': fill }">
    <n-alert v-if="error" type="error" style="margin: 12px 0">
      {{ error }}
      <n-button text @click="pages.load">重试</n-button>
    </n-alert>
    <n-spin :show="busy && !items.length" class="paged-list-spin">
      <VirtualCollection
        :fill="fill"
        :items="items"
        :item-key="itemKey"
        :active="active"
        :item-size="112"
        item-resizable
      >
        <template #default="{ item }"><slot :item="item" /></template>
        <template #empty>
          <n-empty
            v-if="!busy && !error"
            description="这里暂时还没有内容"
            style="padding: 40px 0"
          />
        </template>
        <template #footer>
          <n-button v-if="more" block secondary :loading="busy" @click="pages.load">
            加载更多
          </n-button>
        </template>
      </VirtualCollection>
    </n-spin>
  </div>
</template>
