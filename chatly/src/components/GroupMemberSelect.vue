<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { NAlert, NButton, NCheckbox, NEmpty, NInput, NSpin } from 'naive-ui'
import { api } from '../api/client'
import type { dto_group } from '../api/contracts'
import { useCursorPagination } from '../composables/useCursorPagination'
import type { ListViewport } from '../models/list'
import { groupMemberName, type GroupMemberSelection } from '../models/group-members'
import { chat } from '../stores/chat'
import Avatar from './Avatar.vue'
import VirtualCollection from './VirtualCollection.vue'

const props = withDefaults(
  defineProps<{
    convId: string
    modelValue?: GroupMemberSelection[]
    max?: number
    disabled?: boolean
  }>(),
  { modelValue: () => [], max: 500 },
)
const emit = defineEmits<{ 'update:modelValue': [value: GroupMemberSelection[]] }>()
const search = ref('')
const viewport = ref<ListViewport>()
watch(search, () => viewport.value?.scrollTo({ top: 0 }))
const pages = useCursorPagination<dto_group.ConversationMember>(
  async (cursor) => {
    const data = await api.call('api/group/member_list', {
      conv_id: props.convId,
      after_id: cursor,
      limit: 200,
    })
    return { items: data.items || [], hasMore: data.has_more, next: data.next_id }
  },
  (member) => member.member_uid,
)
const { items, busy, error } = pages
let generation = 0
async function loadAll() {
  const current = generation
  do {
    await pages.load()
  } while (current === generation && pages.more.value && !pages.error.value)
}
watch(
  () => [props.convId, chat.uid],
  (_, previous) => {
    generation++
    pages.reset()
    search.value = ''
    if (previous) emit('update:modelValue', [])
    void loadAll()
  },
  { immediate: true },
)
onScopeDispose(() => generation++)
const friends = computed(() => new Map(chat.friends.map((friend) => [friend.friend_uid, friend])))
const options = computed(() =>
  items.value
    .filter((member) => member.member_status === 0 && member.member_uid !== chat.uid)
    .map((member) => {
      const uid = member.member_uid,
        friend = friends.value.get(uid),
        profile = chat.profiles[uid]
      return {
        uid,
        name: groupMemberName(member),
        avatar: member.avatar_small,
        search: [
          uid,
          member.alias,
          member.nickname,
          friend?.remark,
          profile?.nickname,
          friend?.nickname,
        ]
          .join(' ')
          .toLocaleLowerCase(),
      }
    }),
)
const filtered = computed(() => {
  const query = search.value.trim().toLocaleLowerCase()
  return query ? options.value.filter((member) => member.search.includes(query)) : options.value
})
const selected = computed(() => new Set(props.modelValue.map((member) => member.uid)))
function toggle(member: GroupMemberSelection, checked: boolean) {
  if (
    props.disabled ||
    (checked && (selected.value.has(member.uid) || props.modelValue.length >= props.max))
  )
    return
  emit(
    'update:modelValue',
    checked
      ? [...props.modelValue, { uid: member.uid, name: member.name }]
      : props.modelValue.filter((value) => value.uid !== member.uid),
  )
}
</script>
<template>
  <div class="group-member-select">
    <n-input
      v-model:value="search"
      clearable
      placeholder="搜索群昵称、备注、昵称或 UID"
      aria-label="搜索群成员"
    />
    <p class="muted" role="status">
      已加载 {{ options.length }} 位成员 · 已选择 {{ modelValue.length }} / {{ max }}
      <span v-if="busy">· 正在加载更多成员…</span>
    </p>
    <n-alert v-if="error" type="error">
      {{ error }}
      <n-button text :disabled="busy || disabled" @click="loadAll">重试加载成员</n-button>
    </n-alert>
    <VirtualCollection
      ref="viewport"
      v-if="filtered.length"
      :items="filtered"
      :item-key="(member) => member.uid"
      :item-size="60"
      :gap="0"
      height="240px"
    >
      <template #default="{ item }">
        <n-checkbox
          class="group-member-option"
          :checked="selected.has(item.uid)"
          :disabled="disabled || (!selected.has(item.uid) && modelValue.length >= max)"
          @update:checked="toggle(item, $event)"
        >
          <div class="group-member-label">
            <Avatar :name="item.name" :src="item.avatar" :size="32" />
            <span>
              <b>{{ item.name }}</b>
              <small class="muted">{{ item.uid }}</small>
            </span>
          </div>
        </n-checkbox>
      </template>
    </VirtualCollection>
    <n-spin v-else-if="busy" size="small" />
    <n-empty
      v-else-if="!error"
      :description="search ? '没有匹配的群成员' : '没有可选择的其他成员'"
    />
  </div>
</template>
<style scoped>
.group-member-select {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.group-member-select p {
  margin: 0;
  font-size: 12px;
}
.group-member-option {
  width: 100%;
  align-items: center;
  padding: 8px 0;
}
.group-member-label {
  display: flex;
  align-items: center;
  gap: 10px;
}
.group-member-label span {
  min-width: 0;
  overflow: hidden;
}
.group-member-label b,
.group-member-label small {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
