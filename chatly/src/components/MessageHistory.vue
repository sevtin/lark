<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ArrowDown, ChevronUp, LoaderCircle, RotateCw } from '@lucide/vue'
import VirtualCollection from './VirtualCollection.vue'
import { HistoryScrollDirection, HistoryScrollIntent } from '../models/history-scroll-intent'
import type { ListAnchor, ListViewport } from '../models/list'
import type { TimelineEntry } from '../models/timeline'

const props = defineProps<{
  items: TimelineEntry[]
  loading: boolean
  hasMore: boolean
  following: boolean
  active: boolean
  filtered: boolean
  loadOlder: () => Promise<void>
  loadLatest: () => Promise<void>
}>()
const emit = defineEmits<{ followingChange: [following: boolean] }>()
enum HistoryAction {
  Older = 'older',
  Latest = 'latest',
}
const topLoadDistancePx = 96
const bottomFollowDistancePx = 96
// The virtual list uses this minimum to bound how many rows fill a viewport.
// Recall and system notices are shorter than ordinary message bubbles.
const minimumRowHeightPx = 48
// 留白属于滚动内容，不能缩小实际视口而提前裁切消息。
const contentPaddingTopPx = 40
const contentPaddingBottomPx = 28
const viewport = ref<ListViewport | null>(null)
const nearTop = ref(false)
const nearBottom = ref(true)
const operation = ref<HistoryAction | null>(null)
const failure = ref('')
const failedAction = ref<HistoryAction | null>(null)
const busy = computed(() => props.loading || operation.value !== null)
const showLatest = computed(
  () =>
    !props.filtered &&
    (!nearBottom.value ||
      !props.following ||
      (failure.value && failedAction.value === HistoryAction.Latest)),
)
let disposed = false
let positioning = 0
const scrollIntent = new HistoryScrollIntent(() => performance.now())
let lastScrollTop = 0
let pendingAnchor: ListAnchor | null = null
let readingAnchor: ListAnchor | null = null

function measure(element = viewport.value?.getScrollContainer()) {
  if (!element) {
    nearTop.value = true
    return
  }
  lastScrollTop = element.scrollTop
  nearTop.value = element.scrollTop <= topLoadDistancePx
  nearBottom.value =
    element.scrollHeight - element.scrollTop - element.clientHeight <= bottomFollowDistancePx
}
function onScroll(event: Event) {
  const element = event.target as HTMLElement
  const upwards = element.scrollTop < lastScrollTop
  measure(element)
  if (operation.value === HistoryAction.Older && !positioning && props.active && !props.filtered)
    pendingAnchor = viewport.value?.captureAnchor() || pendingAnchor
  // 初次网络加载期间已经可以阅读本地记录，用户上翻仍应退出跟随。
  // 补页和回到最新的显式操作继续自行维护滚动位置。
  if (
    operation.value !== null ||
    (positioning && !scrollIntent.active) ||
    !props.active ||
    props.filtered
  )
    return
  // Native scroll events also follow virtual-row measurement, viewport resizing
  // and programmatic positioning. Only input-associated scrolling changes intent.
  if (!scrollIntent.observeScroll(nearBottom.value)) {
    if (props.following) void scrollBottom()
    return
  }
  emit('followingChange', nearBottom.value)
  if (upwards && nearTop.value) preloadOlder()
}
function onContentResize() {
  if (disposed || !props.active) return
  if (props.following && operation.value !== HistoryAction.Older && !props.filtered)
    void scrollBottom()
  else measure()
}
function consumeScrollIntent() {
  scrollIntent.consume()
}
function onPointerDown(event: PointerEvent) {
  // VirtualCollection owns the distinction between its container, its library
  // scrollbar and message contents. Touch scrolling begins with touchmove.
  if (event.pointerType !== 'touch' && viewport.value?.isScrollInputTarget(event.target))
    scrollIntent.beginDrag()
}
function onPointerUp() {
  scrollIntent.endDrag()
}
function beginScrollMovement(direction: HistoryScrollDirection): boolean {
  const element = viewport.value?.getScrollContainer()
  if (!element) {
    consumeScrollIntent()
    return false
  }
  return scrollIntent.beginMovement(direction, {
    top: element.scrollTop,
    maximum: Math.max(0, element.scrollHeight - element.clientHeight),
  })
}
function onScrollKey(event: KeyboardEvent) {
  const target = event.target instanceof HTMLElement ? event.target : null
  if (
    event.defaultPrevented ||
    target?.isContentEditable ||
    target?.closest('input, textarea, select') ||
    (event.key === ' ' && target?.closest('button, summary'))
  )
    return
  if (['ArrowUp', 'PageUp', 'Home'].includes(event.key) || (event.key === ' ' && event.shiftKey))
    beginScrollMovement(HistoryScrollDirection.Older)
  else if (['ArrowDown', 'PageDown', 'End', ' '].includes(event.key))
    beginScrollMovement(HistoryScrollDirection.Newer)
}
function canLoadOlder() {
  return !disposed && !busy.value && props.active && props.hasMore
}
function canPreloadOlder() {
  return canLoadOlder() && !(failure.value && failedAction.value === HistoryAction.Older)
}
function onWheel(event: WheelEvent) {
  if (event.ctrlKey || !event.deltaY) return
  const canMove = beginScrollMovement(
    event.deltaY < 0 ? HistoryScrollDirection.Older : HistoryScrollDirection.Newer,
  )
  const requestOlder = event.deltaY < 0 && nearTop.value && !props.filtered && canPreloadOlder()
  if (event.deltaY < 0 && props.active && !props.filtered && (canMove || requestOlder))
    emit('followingChange', false)
  // At the upper edge the viewport cannot move, but pagination can still be
  // real navigation. With neither movement nor pagination, preserve following.
  if (requestOlder) preloadOlder()
}
function preloadOlder() {
  if (!canPreloadOlder()) return
  void older()
}
async function scrollBottom() {
  const revision = scrollIntent.revision
  positioning++
  try {
    await nextTick()
    // 尺寸回调可能早于父组件更新排队，再等待一次以读取新的搜索/跟随状态。
    await nextTick()
    if (
      disposed ||
      revision !== scrollIntent.revision ||
      !props.active ||
      !props.following ||
      props.filtered ||
      operation.value === HistoryAction.Older
    )
      return
    if (props.items.length) viewport.value?.scrollTo({ position: 'bottom' })
    await nextTick()
    if (disposed) return
    measure()
  } finally {
    positioning--
  }
}
async function older() {
  if (!canLoadOlder()) return
  operation.value = HistoryAction.Older
  failure.value = ''
  // 搜索里手动补页只扩大搜索范围，退出后仍沿用筛选前的阅读状态。
  const resumeFollowing = props.filtered && props.following
  emit('followingChange', false)
  pendingAnchor = props.filtered ? readingAnchor : viewport.value?.captureAnchor() || null
  try {
    await props.loadOlder()
    if (disposed || props.filtered || resumeFollowing) return
    if (!props.active) {
      // 隐藏时虚拟视口已卸载，补页后原滚动距离不再对应同一条消息。
      readingAnchor = pendingAnchor
      return
    }
    positioning++
    try {
      await viewport.value?.restoreAnchor(pendingAnchor)
    } finally {
      positioning--
    }
  } catch (error) {
    if (!disposed) {
      failure.value = (error as Error).message
      failedAction.value = HistoryAction.Older
    }
  } finally {
    if (!disposed) {
      pendingAnchor = null
      measure()
      operation.value = null
      if (resumeFollowing) {
        emit('followingChange', true)
        if (!props.filtered && props.active) await scrollBottom()
      }
    }
  }
}
async function latest() {
  if (disposed || busy.value) return
  operation.value = HistoryAction.Latest
  // Explicit navigation supersedes the preceding gesture, including momentum.
  consumeScrollIntent()
  failure.value = ''
  try {
    await props.loadLatest()
    if (disposed) return
    emit('followingChange', true)
    await scrollBottom()
  } catch (error) {
    if (!disposed) {
      failure.value = (error as Error).message
      failedAction.value = HistoryAction.Latest
    }
  } finally {
    if (!disposed) operation.value = null
  }
}
// 在虚拟列表替换为搜索结果前记住阅读位置，修改关键词时不覆盖。
watch(
  [() => props.filtered, () => props.active],
  async ([filtered, active], [wasFiltered, wasActive]) => {
    if (filtered || !active) consumeScrollIntent()
    if (filtered && !wasFiltered) {
      readingAnchor = props.following ? null : viewport.value?.captureAnchor() || null
      return
    }
    if (filtered || !active || !readingAnchor) return
    const anchor = readingAnchor
    readingAnchor = null
    if (props.following || !props.items.some((item) => item.key === anchor.key)) return
    positioning++
    try {
      // 等待 VirtualCollection 完成重新挂载及默认滚动恢复。
      if (!wasActive) await nextTick()
      await viewport.value?.restoreAnchor(anchor)
      measure()
    } finally {
      positioning--
    }
  },
)
watch(
  () => [props.items.at(-1)?.key, props.loading, props.active],
  () => {
    // 首屏消息发布后就定位，不等待网络校准及发送人资料补查结束。
    if (props.following && operation.value !== HistoryAction.Older && !props.filtered)
      void scrollBottom()
  },
)
onMounted(() => {
  window.addEventListener('blur', consumeScrollIntent)
  window.addEventListener('pointerup', onPointerUp)
  window.addEventListener('pointercancel', onPointerUp)
  if (props.following) void scrollBottom()
  else measure()
})
onBeforeUnmount(() => {
  window.removeEventListener('blur', consumeScrollIntent)
  window.removeEventListener('pointerup', onPointerUp)
  window.removeEventListener('pointercancel', onPointerUp)
  disposed = true
})
</script>

<template>
  <div
    class="message-history"
    @wheel.passive="onWheel"
    @touchmove.passive="scrollIntent.begin()"
    @pointerdown="onPointerDown"
    @pointerup="onPointerUp"
    @pointercancel="onPointerUp"
    @keydown="onScrollKey"
    :aria-busy="busy"
  >
    <VirtualCollection
      ref="viewport"
      :items="items"
      :item-key="(entry) => entry.key"
      :item-size="minimumRowHeightPx"
      :padding-top="contentPaddingTopPx"
      :padding-bottom="contentPaddingBottomPx"
      :start-at-bottom="following && !filtered"
      item-resizable
      :active="active"
      fill
      class="message-thread"
      role="log"
      aria-label="聊天消息"
      @scroll="onScroll"
      @content-resize="onContentResize"
    >
      <template #default="{ item }"><slot :item="item" /></template>
      <template #empty><slot name="empty" /></template>
    </VirtualCollection>
    <div v-if="nearTop || !items.length" class="history-status" role="status" aria-live="polite">
      <span v-if="loading || operation === HistoryAction.Older" class="history-status-pill">
        <LoaderCircle :size="14" class="history-spinner" />
        正在加载消息
      </span>
      <button
        v-else-if="failure && failedAction === HistoryAction.Older"
        type="button"
        class="history-status-pill history-retry"
        :title="failure"
        @click="older"
      >
        <RotateCw :size="13" />
        加载失败，点击重试
      </button>
      <button
        v-else-if="hasMore"
        type="button"
        class="history-status-pill history-more"
        @click="older"
        :disabled="busy"
        aria-label="查看更早的消息"
      >
        <ChevronUp :size="13" />
        更早消息
      </button>
      <span v-else-if="items.length" class="history-start">已到最早消息</span>
    </div>
    <div
      v-if="failure && failedAction === HistoryAction.Latest"
      class="history-jump-error"
      role="alert"
    >
      暂时无法回到最新消息，请重试
    </div>
    <Transition name="history-jump">
      <button
        v-if="showLatest || operation === HistoryAction.Latest"
        type="button"
        class="history-jump-button"
        aria-label="回到最新消息"
        title="回到最新消息"
        :disabled="busy"
        @click="latest"
      >
        <LoaderCircle
          v-if="operation === HistoryAction.Latest"
          :size="19"
          class="history-spinner"
        />
        <ArrowDown v-else :size="20" />
        <span>{{ operation === HistoryAction.Latest ? '正在定位' : '回到最新' }}</span>
      </button>
    </Transition>
  </div>
</template>

<style scoped>
.message-history {
  position: relative;
  display: flex;
  flex: 1 1 0%;
  min-height: 0;
  min-width: 0;
  overflow: hidden;
}
.message-thread :deep(.virtual-collection-row) {
  padding-inline: var(--message-inline-padding);
}
.history-status {
  position: absolute;
  top: 6px;
  left: 0;
  right: 0;
  display: flex;
  justify-content: center;
  pointer-events: none;
  z-index: 2;
}
.history-status-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  min-height: 28px;
  padding: 4px 12px;
  border: 1px solid var(--border);
  border-radius: 16px;
  background: var(--surface);
  box-shadow: 0 2px 8px #30251a08;
  color: var(--text);
  font-size: 11px;
  pointer-events: auto;
}
.history-more {
  color: var(--text);
}
.history-retry {
  color: var(--danger);
}
.history-start {
  padding: 7px 12px;
  color: var(--text);
  font-size: 11px;
  background: var(--surface-muted);
  border-radius: 16px;
}
.history-jump-button {
  position: absolute;
  right: 24px;
  bottom: 18px;
  display: flex;
  align-items: center;
  gap: 7px;
  min-height: 42px;
  padding: 10px 15px;
  border: 1px solid var(--border);
  border-radius: 24px;
  color: var(--text-secondary);
  background: var(--surface);
  box-shadow: 0 4px 20px #30251a16;
  z-index: 3;
}
.history-jump-button:hover:not(:disabled) {
  color: var(--primary);
  background: var(--surface-subtle);
  border-color: var(--border-strong);
}
.history-jump-button span {
  font-size: 12px;
}
.history-jump-button:disabled {
  cursor: default;
  opacity: 0.7;
}
.history-jump-error {
  position: absolute;
  right: 24px;
  bottom: 70px;
  padding: 7px 12px;
  border-radius: 8px;
  background: var(--danger-soft);
  color: var(--danger);
  font-size: 12px;
}
.history-spinner {
  animation: history-spin 1s linear infinite;
}
@keyframes history-spin {
  to {
    transform: rotate(360deg);
  }
}
.history-jump-enter-active,
.history-jump-leave-active {
  transition:
    opacity 0.15s,
    transform 0.15s;
}
.history-jump-enter-from,
.history-jump-leave-to {
  opacity: 0;
  transform: translateY(6px);
}
@media (max-width: 760px) {
  .history-jump-button {
    right: 16px;
    bottom: 12px;
    min-height: 44px;
  }
  .history-jump-error {
    right: 16px;
    bottom: 64px;
  }
}
@media (prefers-reduced-motion: reduce) {
  .history-spinner {
    animation: none;
  }
  .history-jump-enter-active,
  .history-jump-leave-active {
    transition: none;
  }
}
</style>
