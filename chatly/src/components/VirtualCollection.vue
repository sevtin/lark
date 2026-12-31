<script setup lang="ts" generic="T extends object">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch, KeepAlive } from 'vue'
import { NVirtualList, type VirtualListInst } from 'naive-ui'
import type { ListAnchor } from '../models/list'

const props = withDefaults(
  defineProps<{
    items: T[]
    itemKey: (item: T, index: number) => string
    itemSize?: number
    itemResizable?: boolean
    minItemWidth?: number
    gap?: number
    active?: boolean
    fill?: boolean
    height?: string
    paddingTop?: number
    paddingBottom?: number
    startAtBottom?: boolean
  }>(),
  {
    itemSize: 96,
    itemResizable: false,
    gap: 17,
    active: true,
    fill: false,
    height: 'min(55dvh, 560px)',
    paddingTop: 0,
    paddingBottom: 0,
    startAtBottom: false,
  },
)
const emit = defineEmits<{ scroll: [event: Event]; contentResize: [] }>()
const container = ref<HTMLElement>()
const list = ref<InstanceType<typeof NVirtualList>>()
const columns = ref(1)
const rows = computed(() => {
  const result: { key: string; items: T[]; start: number }[] = []
  for (let index = 0; index < props.items.length; index += columns.value) {
    result.push({
      key: props.itemKey(props.items[index]!, index),
      items: props.items.slice(index, index + columns.value),
      start: index,
    })
  }
  return result
})
let observer: ResizeObserver | undefined
let contentObserver: ResizeObserver | undefined
watch(
  list,
  (instance) => {
    contentObserver?.disconnect()
    // 输入区伸缩只会改变视口高度，虚拟行测量则可能只改变内容高度。
    const content = instance?.getScrollContent()
    const viewport = instance?.getScrollContainer()
    if (!content || !viewport) return
    contentObserver = new ResizeObserver((entries) => {
      if (props.active && entries.some((entry) => entry.contentRect.height > 0))
        emit('contentResize')
    })
    contentObserver.observe(content)
    contentObserver.observe(viewport)
  },
  { flush: 'post' },
)
onMounted(() => {
  const resize = (width: number) => {
    if (width > 0 && props.minItemWidth)
      columns.value = Math.max(
        1,
        Math.floor((width + props.gap) / (props.minItemWidth + props.gap)),
      )
  }
  resize(container.value!.getBoundingClientRect().width)
  if (props.minItemWidth) {
    observer = new ResizeObserver(([entry]) => {
      if (entry) resize(entry.contentRect.width)
    })
    observer.observe(container.value!)
  }
})
onBeforeUnmount(() => {
  observer?.disconnect()
  contentObserver?.disconnect()
})
let pendingScroll: Parameters<VirtualListInst['scrollTo']> | undefined
let scrollPosition = { top: 0, left: 0 }
let restoringScroll = false
function rememberScroll(event: Event) {
  emit('scroll', event)
  if (!props.active || restoringScroll) return
  const viewport = event.target as HTMLElement
  scrollPosition = { top: viewport.scrollTop, left: viewport.scrollLeft }
}
watch(
  () => props.active,
  async (active) => {
    if (!active) return
    restoringScroll = true
    // KeepAlive 的 activated 早于祖先标签页 v-show 恢复；等本轮 DOM 更新后再恢复。
    await nextTick()
    if (props.active && list.value) {
      if (pendingScroll) {
        list.value.scrollTo(...pendingScroll)
        pendingScroll = undefined
      } else {
        list.value.scrollTo(scrollPosition)
      }
    }
    restoringScroll = false
  },
  { flush: 'sync' },
)

function scrollTo(...args: Parameters<VirtualListInst['scrollTo']>) {
  // 重新激活时，调用方指定的最新位置优先于隐藏前保存的位置。
  if (list.value && !restoringScroll) list.value.scrollTo(...args)
  else pendingScroll = args
}
function captureAnchor(): ListAnchor | null {
  const viewport = list.value?.getScrollContainer()
  if (!viewport) return null
  const top = viewport.getBoundingClientRect().top
  const row = [...viewport.querySelectorAll<HTMLElement>('[data-list-key]')].find(
    (item) => item.getBoundingClientRect().bottom > top,
  )
  return row ? { key: row.dataset.listKey!, offset: row.getBoundingClientRect().top - top } : null
}
async function restoreAnchor(anchor: ListAnchor | null) {
  if (!anchor) return
  await nextTick()
  // 明确对齐目标行顶部；默认模式只保证可见，不能用于按像素恢复锚点。
  list.value?.scrollTo({ key: anchor.key, debounce: false })
  await nextTick()
  const viewport = list.value?.getScrollContainer()
  if (viewport) viewport.scrollTop -= anchor.offset
}
function isScrollInputTarget(target: EventTarget | null): boolean {
  const viewport = list.value?.getScrollContainer()
  if (viewport && target === viewport) return true
  // NVirtualList uses Naive UI's custom scrollbar beside the native viewport.
  // Keep that DOM dependency here, excluding nested scrollbars inside rows.
  const rail = target instanceof Element ? target.closest('[data-scrollbar-rail]') : null
  return !!rail && rail.parentElement === list.value?.$el
}

defineExpose({
  isScrollInputTarget,
  scrollTo,
  captureAnchor,
  restoreAnchor,
  getScrollContainer: () => list.value?.getScrollContainer(),
})
</script>

<template>
  <section
    ref="container"
    class="virtual-collection"
    :class="{ 'virtual-collection-fill': fill }"
    :style="{ height: fill ? undefined : height }"
  >
    <div v-if="$slots.header" class="virtual-collection-header"><slot name="header" /></div>
    <div class="virtual-collection-body">
      <KeepAlive>
        <n-virtual-list
          v-if="active && items.length"
          ref="list"
          :items="rows"
          :item-size="itemSize"
          :item-resizable="itemResizable"
          :padding-top="paddingTop"
          :padding-bottom="paddingBottom"
          :default-scroll-index="startAtBottom ? rows.length - 1 : undefined"
          class="virtual-collection-viewport"
          @scroll="rememberScroll"
        >
          <template #default="{ item: row }">
            <div
              :data-list-key="row.key"
              class="virtual-collection-row"
              :class="{ 'virtual-collection-grid-row': minItemWidth }"
              :style="
                minItemWidth
                  ? {
                      height: `${itemSize}px`,
                      paddingBottom: `${gap}px`,
                      gap: `${gap}px`,
                      gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))`,
                    }
                  : !itemResizable
                    ? { height: `${itemSize}px` }
                    : { minHeight: `${itemSize}px` }
              "
            >
              <slot
                v-for="(item, index) in row.items"
                :key="itemKey(item, row.start + index)"
                :item="item"
                :index="row.start + index"
              />
            </div>
          </template>
        </n-virtual-list>
      </KeepAlive>
      <div v-if="active && !items.length" class="virtual-collection-empty">
        <slot name="empty" />
      </div>
    </div>
    <div v-if="$slots.footer" class="virtual-collection-footer"><slot name="footer" /></div>
  </section>
</template>

<style scoped>
.virtual-collection {
  display: flex;
  flex-direction: column;
  min-height: 0;
  min-width: 0;
  overflow: hidden;
}
.virtual-collection-fill {
  flex: 1 1 0%;
  height: 100%;
}
.virtual-collection-body {
  position: relative;
  flex: 1 1 0%;
  min-height: 0;
  min-width: 0;
  overflow: hidden;
}
.virtual-collection-viewport {
  position: absolute;
  inset: 0;
  height: 100%;
}
.virtual-collection-row {
  display: flow-root;
}
.virtual-collection-grid-row {
  display: grid;
  box-sizing: border-box;
}
.virtual-collection-header,
.virtual-collection-footer {
  flex-shrink: 0;
}
.virtual-collection-empty {
  height: 100%;
  overflow: auto;
}
</style>
