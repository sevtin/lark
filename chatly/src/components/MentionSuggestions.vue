<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { NButton } from 'naive-ui'
import { api } from '../api/client'
import type { dto_group } from '../api/contracts'
import { groupMemberName, type GroupMemberSelection } from '../models/group-members'
import Avatar from './Avatar.vue'

const props = defineProps<{
  convId: string
  memberVersion: string
  open: boolean
  query: string
}>()
const emit = defineEmits<{ select: [member: GroupMemberSelection] }>()
const searchDelayMs = 150
const items = ref<dto_group.MemberSearchItem[]>([])
const canMentionAll = ref(false)
const busy = ref(false)
const error = ref('')
let generation = 0
let timer: ReturnType<typeof setTimeout> | undefined
async function search(current: number) {
  try {
    const data = await api.call('api/group/member_search', {
      conv_id: props.convId,
      keyword: props.query.trim(),
    })
    if (current !== generation || !props.open) return
    items.value = data.items || []
    canMentionAll.value = data.can_mention_all
  } catch (cause) {
    if (current === generation && props.open) error.value = (cause as Error).message
  } finally {
    if (current === generation) busy.value = false
  }
}
function refresh() {
  generation++
  clearTimeout(timer)
  items.value = []
  canMentionAll.value = false
  error.value = ''
  busy.value = props.open
  if (!props.open) return
  const current = generation
  if (props.query.trim()) timer = setTimeout(() => void search(current), searchDelayMs)
  else void search(current)
}
watch(() => [props.convId, props.memberVersion, props.open, props.query], refresh, {
  immediate: true,
})
onScopeDispose(() => {
  generation++
  clearTimeout(timer)
})
const options = computed(() => {
  const query = props.query.toLocaleLowerCase()
  const everyone =
    canMentionAll.value && ('所有人'.includes(query) || 'all'.includes(query))
      ? [{ uid: '0', name: '所有人', avatar: '' }]
      : []
  const members = items.value.map((member) => ({
    uid: member.member_uid,
    name: groupMemberName(member),
    avatar: member.avatar_small,
  }))
  return [...everyone, ...members]
})
const list = ref<HTMLElement | null>(null)
const activeIndex = ref(0)
watch([options, () => props.query], () => (activeIndex.value = 0))
function revealActiveMember() {
  list.value?.querySelector('.mention-option.active')?.scrollIntoView({ block: 'nearest' })
}
watch(activeIndex, revealActiveMember, { flush: 'post' })
watch(list, (element, _, onCleanup) => {
  if (!element) return
  const observer = new ResizeObserver(revealActiveMember)
  observer.observe(element)
  onCleanup(() => observer.disconnect())
})
function move(direction: number) {
  if (!options.value.length) return
  activeIndex.value = (activeIndex.value + direction + options.value.length) % options.value.length
}
function choose(index = activeIndex.value): boolean {
  const member = options.value[index]
  if (!member) return false
  emit('select', { uid: member.uid, name: member.name })
  return true
}
defineExpose({ move, choose })
</script>
<template>
  <div
    v-if="open"
    ref="list"
    class="mention-suggestions"
    role="listbox"
    aria-label="选择要提醒的群成员"
  >
    <div class="mention-suggestions-title">提醒群成员</div>
    <button
      v-for="(member, index) in options"
      :key="member.uid"
      class="mention-option"
      :class="{ active: index === activeIndex }"
      type="button"
      role="option"
      :aria-selected="index === activeIndex"
      @mousedown.prevent
      @click="choose(index)"
    >
      <Avatar :name="member.name" :src="member.avatar" :size="30" :group="member.uid === '0'" />
      <span>{{ member.uid === '0' ? '@所有人' : member.name }}</span>
    </button>
    <div v-if="!options.length && busy" class="mention-suggestions-state">正在搜索成员…</div>
    <div v-else-if="!options.length && !error" class="mention-suggestions-state">
      没有匹配的群成员
    </div>
    <div v-if="error" class="mention-suggestions-state">
      {{ error }}
      <n-button text type="primary" @click="refresh">重试</n-button>
    </div>
  </div>
</template>
<style scoped>
.mention-suggestions {
  position: absolute;
  z-index: 12;
  bottom: calc(100% - 12px);
  left: 25px;
  width: min(360px, calc(100% - 50px));
  /* 绝对定位的百分比高度以输入区为基准，列表只占用其上方可见空间。 */
  max-height: clamp(96px, 100dvh - 100% - 12px, 330px);
  overflow-y: auto;
  padding: 6px;
  border: 1px solid var(--border);
  border-radius: 12px;
  background: var(--surface);
  box-shadow: 0 12px 32px #30251a24;
}
.mention-suggestions-title,
.mention-suggestions-state {
  padding: 8px 10px;
  color: var(--text-secondary);
  font-size: 12px;
}
.mention-option {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  min-height: 42px;
  padding: 5px 10px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--text);
  text-align: left;
  cursor: pointer;
}
.mention-option > span:last-child {
  overflow-wrap: anywhere;
}
.mention-option:hover,
.mention-option.active {
  background: var(--surface-muted);
}
</style>
