<script setup lang="ts">
import { onScopeDispose, ref, watch } from 'vue'
import { NAlert, NButton, NInput } from 'naive-ui'
import { api } from '../api/client'
import type { dto_group } from '../api/contracts'
import { groupMemberName, type GroupMemberSelection } from '../models/group-members'
import { chat } from '../stores/chat'
import Avatar from './Avatar.vue'

const props = defineProps<{
  convId: string
  modelValue: GroupMemberSelection[]
  disabled?: boolean
}>()
const emit = defineEmits<{ 'update:modelValue': [value: GroupMemberSelection[]] }>()
const query = ref('')
const items = ref<dto_group.MemberSearchItem[]>([])
const busy = ref(false)
const error = ref('')
const searchDelayMs = 150
let generation = 0
let timer: ReturnType<typeof setTimeout> | undefined
async function search(current: number) {
  try {
    const data = await api.call('api/group/member_search', {
      conv_id: props.convId,
      keyword: query.value.trim(),
    })
    if (current === generation) items.value = data.items || []
  } catch (cause) {
    if (current === generation) error.value = (cause as Error).message
  } finally {
    if (current === generation) busy.value = false
  }
}
function refresh() {
  const current = ++generation
  clearTimeout(timer)
  items.value = []
  error.value = ''
  busy.value = true
  if (query.value.trim()) timer = setTimeout(() => void search(current), searchDelayMs)
  else void search(current)
}
watch(
  () => [props.convId, chat.uid],
  () => {
    query.value = ''
    refresh()
  },
  { immediate: true },
)
watch(query, refresh)
onScopeDispose(() => {
  generation++
  clearTimeout(timer)
})
function select(member: dto_group.MemberSearchItem) {
  if (props.disabled) return
  emit('update:modelValue', [{ uid: member.member_uid, name: groupMemberName(member) }])
}
</script>
<template>
  <div class="funding-member-search">
    <div v-if="modelValue[0]" class="funding-selected-member">已选择：{{ modelValue[0].name }}</div>
    <n-input
      v-model:value="query"
      placeholder="搜索群内昵称、别名或成员ID"
      :maxlength="64"
      :disabled="disabled"
      clearable
    />
    <div class="funding-member-options" role="listbox" aria-label="选择收款成员">
      <button
        v-for="member in items"
        :key="member.member_uid"
        type="button"
        role="option"
        :aria-selected="modelValue[0]?.uid === member.member_uid"
        :disabled="disabled"
        @click="select(member)"
      >
        <Avatar :name="groupMemberName(member)" :src="member.avatar_small" :size="30" />
        <span>{{ groupMemberName(member) }}</span>
        <span v-if="modelValue[0]?.uid === member.member_uid">✓</span>
      </button>
      <small v-if="busy">正在搜索成员…</small>
      <small v-else-if="!items.length && !error">没有匹配的群成员</small>
    </div>
    <n-alert v-if="error" type="error">
      {{ error }}
      <n-button text @click="refresh">重试</n-button>
    </n-alert>
    <small>每次最多显示20名成员，可输入昵称、别名或成员ID搜索。</small>
  </div>
</template>
<style scoped>
.funding-member-search {
  display: grid;
  gap: 8px;
}
.funding-selected-member {
  color: var(--primary);
  font-weight: 600;
}
.funding-member-options {
  max-height: 180px;
  overflow-y: auto;
  display: grid;
  gap: 4px;
}
.funding-member-options button {
  display: flex;
  gap: 10px;
  align-items: center;
  border: 0;
  border-radius: 8px;
  padding: 8px;
  background: transparent;
  text-align: left;
  cursor: pointer;
  color: inherit;
}
.funding-member-options button[aria-selected='true'] {
  background: var(--primary-soft);
}
small {
  color: var(--text-muted);
}
</style>
