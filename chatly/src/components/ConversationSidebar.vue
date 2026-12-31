<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { NButton, NInput, NDropdown, NSpin } from 'naive-ui'
import {
  Plus,
  Search,
  BellOff,
  Pin,
  Inbox,
  RefreshCw,
  MoreHorizontal,
  LoaderCircle,
} from '@lucide/vue'
import Avatar from './Avatar.vue'
import VirtualCollection from './VirtualCollection.vue'
import type { ListViewport } from '../models/list'
import { chat } from '../stores/chat'
import { preview, timeLabel, type Conversation } from '../models/chat'
import { conversationSettingsMenu } from '../models/conversation-list'

const props = withDefaults(
  defineProps<{
    status: string
    active?: boolean
    unreadLoading?: boolean
    pendingSettings: ReadonlySet<string>
  }>(),
  { active: true },
)
const emit = defineEmits<{
  select: [conversation: Conversation]
  setting: [action: string, conversation: Conversation]
  contacts: []
  addContact: []
  createGroup: []
  unreadCount: []
  sync: []
}>()
const filter = ref('all'),
  search = ref('')
const searchModifier = /Mac|iPhone|iPad|iPod/.test(navigator.platform) ? '⌘' : 'Ctrl'
const unreadConversations = computed(
  () =>
    chat.conversations.filter(
      (conversation) => Number(conversation.unread_count) > 0 || conversation.settings.unread_mark,
    ).length,
)
const virtualList = ref<ListViewport>()
const conversationKey = (item: Conversation) => item.conversation.conv_id
const filtered = computed(() => {
  const needle = search.value.trim().toLowerCase()
  if (filter.value === 'all' && !needle) return chat.conversations
  return chat.conversations.filter((conversation) => {
    if (
      filter.value === 'unread' &&
      !Number(conversation.unread_count) &&
      !conversation.settings.unread_mark
    )
      return false
    if (filter.value === 'groups' && conversation.conversation.conv_type !== 2) return false
    return (
      !needle ||
      `${conversation.title || ''}${preview(conversation.last)}`.toLowerCase().includes(needle)
    )
  })
})
const menu = ref<{ id: string; index: number; x: number; y: number }>()
const target = computed(() => {
  if (!menu.value) return
  const item = filtered.value[menu.value.index]
  return item && conversationKey(item) === menu.value.id ? item : undefined
})
// 菜单定位在屏幕坐标上，原行移走后不能继续操作或在重现时自动弹出。
watch(target, (item) => {
  if (!item) menu.value = undefined
})
function showMenu(event: MouseEvent, item: Conversation, index: number) {
  const id = conversationKey(item)
  if (props.pendingSettings.has(id)) return
  const bounds = (event.currentTarget as HTMLElement).getBoundingClientRect()
  menu.value =
    event.type === 'contextmenu'
      ? { id, index, x: event.clientX, y: event.clientY }
      : { id, index, x: bounds.left, y: bounds.bottom }
}
function chooseSetting(action: string) {
  const item = target.value
  menu.value = undefined
  if (item) emit('setting', action, item)
}
watch([filter, search], () => virtualList.value?.scrollTo({ top: 0 }))
watch([filter, search, () => props.active], () => {
  menu.value = undefined
})
function searchKeydown(event: KeyboardEvent) {
  if (event.isComposing) return
  const input = event.target as HTMLInputElement
  if (event.key === 'Escape') {
    event.preventDefault()
    search.value = ''
    input.blur()
  } else if (event.key === 'Enter' && search.value.trim() && filtered.value.length) {
    event.preventDefault()
    emit('select', filtered.value[0]!)
    input.blur()
  }
}
function showAllConversations() {
  search.value = ''
  filter.value = 'all'
}
</script>
<template>
  <aside class="conversation-sidebar">
    <header class="sidebar-header">
      <div class="section-line">
        <div class="sidebar-title">
          <h1>消息</h1>
          <span>{{ chat.conversations.length }}</span>
        </div>
        <n-dropdown
          trigger="click"
          :options="[
            { label: '添加好友 / 群', key: 'contacts' },
            { label: '发起群聊', key: 'groups' },
          ]"
          @select="(key) => (key === 'groups' ? emit('createGroup') : emit('addContact'))"
        >
          <n-button circle quaternary aria-label="新建聊天"><Plus :size="21" /></n-button>
        </n-dropdown>
      </div>
      <n-input
        v-model:value="search"
        clearable
        placeholder="搜索会话或最近消息"
        class="conversation-search"
        :input-props="{
          'aria-label': '搜索会话或最近消息',
          'aria-keyshortcuts': 'Meta+K Control+K',
        }"
        @keydown="searchKeydown"
      >
        <template #prefix><Search :size="17" /></template>
        <template #suffix>
          <kbd v-if="!search" class="search-shortcut" aria-hidden="true">
            <span>{{ searchModifier }}</span>
            <span>K</span>
          </kbd>
        </template>
      </n-input>
      <div class="filter-tabs ui-segmented" role="group" aria-label="会话筛选">
        <button
          v-for="[key, label] in [
            ['all', '全部'],
            ['unread', '未读'],
            ['groups', '群聊'],
          ]"
          :key="key"
          :class="{ selected: filter === key }"
          :aria-pressed="filter === key"
          :aria-label="key === 'unread' ? `未读，${unreadConversations} 个会话` : label"
          @click="filter = key"
        >
          {{ label }}
          <span v-if="key === 'unread' && unreadConversations" class="filter-count">
            {{ unreadConversations > 99 ? '99+' : unreadConversations }}
          </span>
        </button>
      </div>
    </header>
    <div class="conversation-list">
      <n-spin :show="chat.loading && !chat.conversations.length" class="conversation-list-spin">
        <VirtualCollection
          ref="virtualList"
          :items="filtered"
          :item-key="conversationKey"
          :item-size="86"
          :active="active"
          @scroll="menu = undefined"
          fill
        >
          <template #default="{ item: c, index }">
            <div class="conversation-row" @contextmenu.prevent="showMenu($event, c, index)">
              <button
                class="conversation-item"
                :class="{
                  selected: chat.selected?.conversation.conv_id === c.conversation.conv_id,
                  pinned: c.settings.pinned_order,
                  'is-muted': chat.isMuted(c),
                }"
                :aria-current="
                  chat.selected?.conversation.conv_id === c.conversation.conv_id
                    ? 'true'
                    : undefined
                "
                @click="emit('select', c)"
              >
                <Avatar
                  :name="c.title"
                  :src="c.avatar"
                  :group="c.conversation.conv_type === 2"
                  :size="46"
                />
                <div class="conversation-summary">
                  <div class="conversation-top">
                    <Pin
                      v-if="c.settings.pinned_order"
                      class="conversation-pin"
                      aria-label="已置顶"
                      :size="13"
                    />
                    <b>{{ c.title }}</b>
                    <time>{{ timeLabel(c.last?.srv_ts) }}</time>
                  </div>
                  <div class="conversation-bottom">
                    <p>
                      <span v-if="chat.drafts[c.conversation.conv_id]" class="draft-label">
                        [草稿]
                      </span>
                      {{ chat.drafts[c.conversation.conv_id] || preview(c.last) }}
                    </p>
                    <BellOff v-if="chat.isMuted(c)" aria-label="消息免打扰" :size="14" />
                    <span
                      v-if="Number(c.unread_count) || c.settings.unread_mark"
                      class="unread-count"
                      aria-hidden="true"
                    >
                      {{ Number(c.unread_count) > 99 ? '99+' : Number(c.unread_count) || '•' }}
                    </span>
                    <span v-if="Number(c.unread_count) || c.settings.unread_mark" class="sr-only">
                      {{ Number(c.unread_count) ? `${c.unread_count} 条未读消息` : '标记未读' }}
                    </span>
                  </div>
                </div>
              </button>
              <button
                class="conversation-more"
                :aria-label="`更多操作：${c.title}`"
                aria-haspopup="menu"
                :aria-expanded="menu?.id === conversationKey(c)"
                :disabled="pendingSettings.has(conversationKey(c))"
                @click="showMenu($event, c, index)"
              >
                <LoaderCircle
                  v-if="pendingSettings.has(conversationKey(c))"
                  class="spinning"
                  :size="15"
                />
                <MoreHorizontal v-else :size="17" />
              </button>
            </div>
          </template>
          <template #empty>
            <div v-if="!chat.loading" class="sidebar-empty">
              <Inbox :size="32" :stroke-width="1.3" />
              <p>
                {{
                  search
                    ? '没有匹配的会话或最近消息'
                    : filter === 'unread'
                      ? '没有未读会话'
                      : filter === 'groups'
                        ? '还没有群聊'
                        : '你的对话，将从这里开始'
                }}
              </p>
              <n-button
                v-if="search || filter !== 'all'"
                text
                type="primary"
                @click="showAllConversations"
              >
                查看全部会话
              </n-button>
              <n-button v-else text type="primary" @click="emit('contacts')">找朋友聊聊</n-button>
            </div>
          </template>
        </VirtualCollection>
      </n-spin>
    </div>
    <n-dropdown
      v-if="menu && target"
      trigger="manual"
      placement="bottom-end"
      :show="true"
      :x="menu.x"
      :y="menu.y"
      :options="
        conversationSettingsMenu(target, chat.isMuted(target), pendingSettings.has(menu.id))
      "
      @clickoutside="menu = undefined"
      @select="chooseSetting"
      @update:show="
        (show) => {
          if (!show) menu = undefined
        }
      "
    />
    <footer class="sync-footer">
      <span
        role="status"
        :class="{ 'sync-error': chat.error, 'sync-offline': status !== 'online' }"
      >
        {{
          chat.error
            ? '同步暂不可用'
            : chat.syncing
              ? '正在同步…'
              : status === 'online'
                ? '已连接，消息实时同步'
                : '正在重连，自动同步中'
        }}
      </span>
      <n-button text size="tiny" :loading="unreadLoading" @click="emit('unreadCount')">
        未读总数
      </n-button>
      <button aria-label="同步消息" title="同步消息" :disabled="chat.syncing" @click="emit('sync')">
        <RefreshCw :size="14" :class="{ spinning: chat.syncing }" />
      </button>
    </footer>
  </aside>
</template>
