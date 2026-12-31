<script setup lang="ts">
import { ref, computed, watch, onMounted, onUnmounted, nextTick, defineAsyncComponent } from 'vue'
import {
  NButton,
  NInput,
  NDropdown,
  NPopover,
  NBadge,
  NEmpty,
  NDrawer,
  NDrawerContent,
  NAlert,
  useMessage,
} from 'naive-ui'
import {
  MessageSquare,
  Users,
  Settings,
  Search,
  Plus,
  Smile,
  Paperclip,
  Image,
  Send,
  MoreHorizontal,
  Pin,
  ChevronLeft,
  RefreshCw,
  Check,
  X,
  PanelRight,
  AtSign,
  Gift,
  ArrowLeftRight,
} from '@lucide/vue'
import Avatar from '../components/Avatar.vue'
import BrandMark from '../components/BrandMark.vue'
import VoiceRecorder from '../components/VoiceRecorder.vue'
import ContactsPanel from '../components/ContactsPanel.vue'
import ContactCardDialog from '../components/ContactCardDialog.vue'
import type { CardConversation } from '../models/contact'
import SettingsPanel from '../components/SettingsPanel.vue'
import WalletPanel from '../components/WalletPanel.vue'
import FundingDetailDialog from '../components/FundingDetailDialog.vue'
import FundingComposeDialog from '../components/FundingComposeDialog.vue'
import type { FundingKind, FundingRequest } from '../models/funding'
const fundingOpen = ref(false)
const settingsRevision = ref(0)
const fundingContext = ref<{
  kind: FundingKind
  convId: string
  convType: number
  peerName?: string
  peerAvatar?: string
}>({ kind: 'transfer', convId: '', convType: 1 })
const walletOpen = ref(false),
  walletVisited = ref(false),
  walletStartView = ref<'overview' | 'security'>('overview')
import GroupPanel from '../components/GroupPanel.vue'
import ActionDialog from '../components/ActionDialog.vue'
import ForwardDialog from '../components/ForwardDialog.vue'
import ForwardRecordDialog from '../components/ForwardRecordDialog.vue'
import MessageContent from '../components/MessageContent.vue'
import PagedList from '../components/PagedList.vue'
import ConversationSidebar from '../components/ConversationSidebar.vue'
import MessageHistory from '../components/MessageHistory.vue'
import ChatMessageRow from '../components/ChatMessageRow.vue'
import PendingMessageRow from '../components/PendingMessageRow.vue'
import MentionSuggestions from '../components/MentionSuggestions.vue'
import { messageTimeline } from '../models/timeline'
import { api, sameSession } from '../api/client'
import { ChatConnection } from '../api/connection'
import { notifications } from '../stores/notifications'
import { chat } from '../stores/chat'
import { preview, timeLabel, recallLabel, type Conversation } from '../models/chat'
import { canForwardMessage } from '../composables/useMessageSelection'
import { maxForwardMessages } from '../api/forward'
import { useChatActions } from '../composables/useChatActions'
import { useCreateGroup } from '../composables/useCreateGroup'
import { useComposer } from '../composables/useComposer'
import { useMessageSenders } from '../composables/useMessageSenders'
const MessageAuditDialog = defineAsyncComponent(
  () => import('../components/MessageAuditDialog.vue'),
)
const toast = useMessage(),
  section = ref('chats'),
  contactsVisited = ref(false),
  contactsTab = ref('friends'),
  settingsVisited = ref(false),
  mobileChat = ref(false),
  messageFilter = ref(''),
  showMessageAudit = ref(false),
  imageInput = ref<HTMLInputElement | null>(null),
  fileInput = ref<HTMLInputElement | null>(null)
const singleColumn = window.matchMedia('(max-width: 760px)')
const narrow = ref(singleColumn.matches)
function updateLayout() {
  narrow.value = singleColumn.matches
}
const historyActive = computed(
  () => section.value === 'chats' && (!narrow.value || mobileChat.value),
)
watch(
  () => historyActive.value && !messageFilter.value.trim(),
  (visible) => chat.setHistoryVisible(visible),
  { immediate: true, flush: 'post' },
)
watch(
  () => `${chat.uid}:${chat.selected?.conversation.conv_id}`,
  () => {
    showMessageAudit.value = false
  },
)
const {
  drawer,
  groupId,
  readerSeq,
  reply,
  showSearch,
  pinnedVersion,
  forwardMessages,
  forwardRecord,
  inspectForward,
  selectingMessages,
  selectedMessageIDs,
  selectedMessages,
  toggleMessage,
  cancelMessageSelection,
  forwardSelection,
  pendingSettings,
  changeSetting,
  conversationMenu,
  conversationAction,
  queryUnreadCount,
  unreadLoading,
  messageMenu,
  messageAction,
  card,
  cardTarget,
  openInfo,
} = useChatActions()
watch(showSearch, (open) => {
  if (!open) {
    messageFilter.value = ''
    return
  }
  void nextTick(() => document.querySelector<HTMLInputElement>('.history-search input')?.focus())
})
const headerMenu = computed(() => [
  ...conversationMenu.value,
  { type: 'divider' as const, key: 'debug-divider' },
  { label: '消息调试', key: 'debug' },
])
function headerAction(action: string) {
  if (action === 'debug') showMessageAudit.value = true
  else void conversationAction(action)
}
function historySearchKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape' || event.isComposing) return
  event.preventDefault()
  showSearch.value = false
}
const {
  draft,
  editor,
  mentionPicker,
  mentionTrigger,
  activeDraftMentions,
  canSendDraft,
  removeMention,
  updateMentionQuery,
  selectMention,
  beginMention,
  uploading,
  send,
  enter,
  attachment,
  sendAttachment,
  paste,
  drop,
  share,
} = useComposer(reply)
const mentionTags = ref<HTMLElement | null>(null)
watch(
  () => activeDraftMentions.value.at(-1)?.uid,
  () => {
    const tags = mentionTags.value
    if (tags) tags.scrollTop = tags.scrollHeight
  },
  { flush: 'post' },
)
function setEditor(instance: unknown) {
  editor.value = instance as typeof editor.value
}
function setMentionPicker(instance: unknown) {
  mentionPicker.value = instance as typeof mentionPicker.value
}
const { sender, recallActorName } = useMessageSenders()
const messages = computed(() => {
  const needle = messageFilter.value.trim().toLowerCase()
  return needle
    ? chat.messages.filter((message) => preview(message).toLowerCase().includes(needle))
    : chat.messages
})
const pending = computed(() =>
  chat.pending.filter((message) => message.conv_id === chat.selected?.conversation.conv_id),
)
const timeline = computed(() => messageTimeline(messages.value, pending.value))
let connected = false
const connection = new ChatConnection(
  (message) => chat.receive(message),
  () => {
    if (connected) void chat.sync()
    connected = true
  },
  () => {
    toast.warning('当前 Web 会话已在其他窗口连接')
    api.expire()
  },
  (event) => chat.receiveEvent(event),
)
let poll: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  // Register component-owned resources synchronously; async bootstrap must never
  // create timers/listeners after this shell has already been unmounted.
  poll = setInterval(() => {
    if (
      connection.state.status !== 'online' ||
      Date.now() - Math.max(chat.lastSyncAt, chat.lastHistoryLoadAt) > 30000 ||
      (!chat.automaticConversationListRetriesExhausted && chat.activityPollDue)
    )
      void chat.sync(false)
  }, 5000)
  singleColumn.addEventListener('change', updateLayout)
  window.addEventListener('online', reconcile)
  document.addEventListener('visibilitychange', visible)
  window.addEventListener('keydown', shortcut)
  if (!chat.profile && !chat.loading) void chat.start()
  // Bootstrap restores its cache asynchronously; transport starts immediately
  // and the store queues events until restoration completes.
  connection.start()
})
onUnmounted(() => {
  connection.stop()
  clearInterval(poll)
  singleColumn.removeEventListener('change', updateLayout)
  window.removeEventListener('online', reconcile)
  document.removeEventListener('visibilitychange', visible)
  window.removeEventListener('keydown', shortcut)
})
async function openCardConversation(target: CardConversation) {
  const session = api.sessions.read()
  try {
    await chat.openConversation(target.id, target.type, target.title, target.avatar)
    if (!sameSession(session, api.sessions.read())) return
    section.value = 'chats'
    mobileChat.value = true
  } catch (e) {
    if (sameSession(session, api.sessions.read())) toast.error((e as Error).message)
  }
}
function openCardSelf() {
  section.value = 'settings'
  walletOpen.value = false
}
function openCardGroup(id: string) {
  groupId.value = id
  drawer.value = 'group'
}
function showWallet(start: 'overview' | 'security' = 'overview') {
  fundingOpen.value = false
  walletStartView.value = start
  walletVisited.value = true
  walletOpen.value = true
  section.value = 'settings'
}
function openChatFunding(kind: FundingKind) {
  const selected = chat.selected
  if (!selected || ![1, 2].includes(selected.conversation.conv_type)) return
  fundingContext.value = {
    kind,
    convId: selected.conversation.conv_id,
    convType: selected.conversation.conv_type,
    peerName: selected.title,
    peerAvatar: selected.avatar,
  }
  fundingOpen.value = true
}
function resumeFunding(request: FundingRequest) {
  if ((request.mode !== 'transfer' && request.mode !== 'envelope') || !request.convId) return
  const conversation = chat.conversations.find(
    (item) => item.conversation.conv_id === request.convId,
  )
  fundingContext.value = {
    kind: request.mode,
    convId: request.convId,
    convType: request.convType,
    peerName: conversation?.title || '原私聊好友',
    peerAvatar: conversation?.avatar,
  }
  fundingOpen.value = true
}
function shortcut(event: KeyboardEvent) {
  if ((event.metaKey || event.ctrlKey) && event.key === 'k') {
    event.preventDefault()
    section.value = 'chats'
    mobileChat.value = false
    nextTick(() => document.querySelector<HTMLInputElement>('.conversation-search input')?.focus())
  }
}
function addContact() {
  contactsTab.value = 'discover'
  section.value = 'contacts'
}
function sync() {
  void chat.sync(true, true)
}
function reconcile() {
  void chat.sync()
}
function visible() {
  if (document.visibilityState === 'visible') reconcile()
}
watch(section, (value) => {
  if (value === 'contacts') contactsVisited.value = true
  if (value === 'settings') settingsVisited.value = true
})
watch(
  () => chat.selected?.conversation.conv_id,
  () => {
    fundingOpen.value = false
    reply.value = null
    messageFilter.value = ''
    showSearch.value = false
  },
)
const { createGroup } = useCreateGroup(() => {
  section.value = 'chats'
  mobileChat.value = true
})
async function select(conversation: Conversation) {
  section.value = 'chats'
  mobileChat.value = true
  await chat.select(conversation)
}
</script>
<template>
  <div
    class="app-shell"
    :class="{ 'mobile-chat': mobileChat && section === 'chats' && !!chat.selected }"
  >
    <nav class="rail">
      <a class="rail-logo" href="#" aria-label="Chatly" @click.prevent="section = 'chats'">
        <BrandMark />
      </a>
      <div class="rail-nav">
        <n-badge :value="chat.notificationUnread" :max="99" :show="chat.notificationUnread > 0">
          <button
            class="rail-button"
            :class="{ active: section === 'chats' }"
            aria-label="消息"
            :aria-current="section === 'chats' ? 'page' : undefined"
            @click="
              () => {
                section = 'chats'
                mobileChat = false
              }
            "
          >
            <MessageSquare :size="23" />
            <span>消息</span>
          </button>
        </n-badge>
        <n-badge dot :show="notifications.friendPending || notifications.groupPending">
          <button
            class="rail-button"
            :class="{ active: section === 'contacts' }"
            aria-label="通讯录"
            :aria-current="section === 'contacts' ? 'page' : undefined"
            @click="section = 'contacts'"
          >
            <Users :size="23" />
            <span>通讯录</span>
          </button>
        </n-badge>
      </div>
      <div class="rail-bottom">
        <button
          class="rail-button"
          :class="{ active: section === 'settings' }"
          aria-label="设置"
          :aria-current="section === 'settings' ? 'page' : undefined"
          @click="section = 'settings'"
        >
          <Settings :size="22" />
          <span>设置</span>
        </button>
        <button class="self-avatar" aria-label="我的资料" @click="section = 'settings'">
          <Avatar
            :name="chat.profile?.nickname || '我'"
            :src="chat.profile?.avatar_small"
            :size="38"
          />
        </button>
      </div>
    </nav>
    <ConversationSidebar
      v-show="section === 'chats'"
      :active="section === 'chats'"
      :status="connection.state.status"
      :unread-loading="unreadLoading"
      :pending-settings="pendingSettings"
      @setting="changeSetting"
      @select="select"
      @contacts="section = 'contacts'"
      @add-contact="addContact"
      @create-group="createGroup"
      @unread-count="queryUnreadCount"
      @sync="sync"
    />
    <main v-show="section === 'chats'" class="chat-main">
      <template v-if="chat.selected">
        <header class="chat-header">
          <button
            class="mobile-back icon-button"
            aria-label="返回会话列表"
            @click="mobileChat = false"
          >
            <ChevronLeft />
          </button>
          <Avatar
            :name="chat.selected.title"
            :src="chat.selected.avatar"
            :size="42"
            :group="chat.selected.conversation.conv_type === 2"
          />
          <button
            class="chat-person"
            :aria-label="`查看${chat.selected.title}的聊天信息`"
            @click="openInfo"
          >
            <h2>{{ chat.selected.title }}</h2>
            <span>
              {{
                chat.selected.conversation.conv_type === 2
                  ? chat.selected.conversation.member_count
                    ? `${chat.selected.conversation.member_count} 位成员 · 群聊`
                    : '群聊'
                  : '私聊'
              }}
            </span>
          </button>
          <div class="header-actions">
            <n-button
              quaternary
              circle
              title="搜索已加载的消息"
              aria-label="搜索消息"
              @click="showSearch = !showSearch"
            >
              <Search :size="20" />
            </n-button>
            <n-button quaternary circle title="聊天信息" aria-label="聊天信息" @click="openInfo">
              <PanelRight :size="20" />
            </n-button>
            <span class="header-divider"></span>
            <n-dropdown trigger="click" :options="headerMenu" @select="headerAction">
              <n-button quaternary circle title="更多会话操作" aria-label="更多会话操作">
                <MoreHorizontal :size="23" />
              </n-button>
            </n-dropdown>
          </div>
        </header>
        <div v-if="showSearch" class="history-search">
          <n-input
            v-model:value="messageFilter"
            clearable
            placeholder="搜索已加载的消息（可加载更早记录）"
            :input-props="{ 'aria-label': '搜索已加载的消息' }"
            @keydown="historySearchKeydown"
          >
            <template #prefix><Search :size="16" /></template>
          </n-input>
          <n-button
            text
            @click="
              () => {
                showSearch = false
                messageFilter = ''
              }
            "
          >
            取消
          </n-button>
        </div>
        <n-alert v-if="chat.error" type="warning" :bordered="false" class="sync-alert">
          {{ chat.error }}
          <template #icon><RefreshCw :size="18" /></template>
          <n-button text @click="sync">重新同步</n-button>
        </n-alert>
        <MessageHistory
          :key="chat.selected.conversation.conv_id"
          :items="timeline"
          :loading="chat.history.loading"
          :has-more="chat.history.more"
          :following="chat.history.following"
          :active="historyActive"
          :filtered="!!messageFilter.trim()"
          :load-older="() => chat.older()"
          :load-latest="() => chat.loadHistory(true)"
          @following-change="(following) => chat.history.setFollowing(following)"
        >
          <template #empty>
            <n-empty
              v-if="!chat.history.loading"
              :description="
                messageFilter.trim()
                  ? '没有匹配的已加载消息'
                  : chat.history.more
                    ? '暂无可显示的消息，可向上查看历史'
                    : '发送第一条消息，打个招呼吧'
              "
              class="thread-empty"
            >
              <template #icon><MessageSquare :size="42" :stroke-width="1.2" /></template>
            </n-empty>
          </template>
          <template #default="{ item: entry }">
            <ChatMessageRow
              v-if="entry.type === 'message'"
              :message="entry.message"
              :show-time="entry.showTime"
              :own="entry.message.sender_uid === chat.uid"
              :read-status="chat.messageReadStatus(entry.message)"
              :name="sender(entry.message).name"
              :avatar="sender(entry.message).avatar"
              :recall-text="
                recallLabel(
                  entry.message,
                  chat.uid,
                  chat.selected.conversation.conv_type === 2,
                  recallActorName(entry.message),
                )
              "
              :menu="selectingMessages ? [] : messageMenu(entry.message)"
              :selecting="selectingMessages"
              :selected="selectedMessageIDs.has(entry.message.srv_msg_id)"
              :selectable="
                canForwardMessage(entry.message) &&
                (selectedMessageIDs.has(entry.message.srv_msg_id) ||
                  selectedMessages.length < maxForwardMessages)
              "
              @toggle="toggleMessage(entry.message)"
              @inspect-forward="inspectForward"
              @action="messageAction($event, entry.message)"
              @card="card"
            />
            <PendingMessageRow
              v-else
              :pending="entry.pending"
              :profile="chat.profile"
              @retry="chat.transmit"
            />
          </template>
        </MessageHistory>
        <div v-if="selectingMessages" class="message-selection-bar">
          <span>已选 {{ selectedMessages.length }} / {{ maxForwardMessages }} 条消息</span>
          <n-button @click="cancelMessageSelection">取消多选</n-button>
          <n-button type="primary" :disabled="!selectedMessages.length" @click="forwardSelection">
            转发所选消息
          </n-button>
        </div>
        <div v-else class="composer" @dragover.prevent @drop.prevent="drop">
          <div v-if="reply" class="reply-preview">
            <span class="grow">回复 {{ sender(reply).name }}：{{ preview(reply) }}</span>
            <button class="icon-button" aria-label="取消回复" @click="reply = null">
              <X :size="16" />
            </button>
          </div>
          <n-alert v-if="!chat.canWrite()" type="warning">你已无权在此会话编辑或发送消息</n-alert>
          <div v-if="chat.canWrite()" class="composer-tools">
            <template v-if="[1, 2].includes(chat.selected?.conversation.conv_type || 0)">
              <n-button
                quaternary
                aria-label="红包"
                title="红包"
                @click="openChatFunding('envelope')"
              >
                <Gift :size="20" />
              </n-button>
              <n-button
                quaternary
                aria-label="转账"
                title="转账"
                @click="openChatFunding('transfer')"
              >
                <ArrowLeftRight :size="20" />
              </n-button>
            </template>
            <n-popover trigger="click" placement="top-start">
              <template #trigger>
                <n-button quaternary aria-label="表情" title="表情"><Smile :size="20" /></n-button>
              </template>
              <div class="emoji-grid">
                <button
                  v-for="emoji in [
                    '😊',
                    '😂',
                    '🥰',
                    '😎',
                    '🤔',
                    '🥹',
                    '🎉',
                    '👍',
                    '❤️',
                    '🌿',
                    '☕',
                    '✨',
                    '🙌',
                    '👋',
                    '🌈',
                    '🐱',
                    '💪',
                    '🙏',
                    '🔥',
                    '✅',
                    '😴',
                    '🍕',
                    '🎂',
                    '🚀',
                  ]"
                  :key="emoji"
                  @click="draft += emoji"
                >
                  {{ emoji }}
                </button>
              </div>
            </n-popover>
            <n-button
              v-if="chat.selected.conversation.conv_type === 2"
              quaternary
              aria-label="@ 群成员"
              title="@ 群成员"
              :disabled="!chat.canWrite()"
              @click="beginMention"
            >
              <AtSign :size="20" />
            </n-button>
            <button
              class="tool-upload"
              type="button"
              aria-label="发送图片"
              title="发送图片"
              :disabled="uploading"
              @click="imageInput?.click()"
            >
              <Image :size="20" />
            </button>
            <input
              ref="imageInput"
              type="file"
              accept="image/*"
              hidden
              :disabled="uploading"
              @change="attachment"
            />
            <VoiceRecorder :key="chat.selected?.conversation.conv_id" @recorded="sendAttachment" />
            <button
              class="tool-upload"
              type="button"
              aria-label="发送文件、语音或视频"
              title="发送文件、语音或视频"
              :disabled="uploading"
              @click="fileInput?.click()"
            >
              <Paperclip :size="20" />
            </button>
            <input ref="fileInput" type="file" hidden :disabled="uploading" @change="attachment" />
            <n-dropdown
              trigger="click"
              :options="[
                { label: '分享链接', key: 'link' },
                { label: '分享名片', key: 'card' },
                { label: '分享位置', key: 'location' },
                ...(chat.selected.conversation.conv_type === 2
                  ? [{ label: '仅向指定成员发送', key: 'private_message' }]
                  : []),
              ]"
              @select="share"
            >
              <n-button quaternary aria-label="更多消息类型" title="更多消息类型">
                <Plus :size="20" />
              </n-button>
            </n-dropdown>
            <span class="grow"></span>
            <n-button
              quaternary
              class="composer-history"
              aria-label="置顶消息"
              title="置顶消息"
              @click="drawer = 'pinned'"
            >
              <Pin :size="20" />
            </n-button>
          </div>
          <MentionSuggestions
            v-if="chat.selected.conversation.conv_type === 2"
            :ref="setMentionPicker"
            :conv-id="chat.selected.conversation.conv_id"
            :member-version="chat.selected.conversation.member_ver || ''"
            :open="!!mentionTrigger"
            :query="mentionTrigger?.query || ''"
            @select="selectMention"
          />
          <div
            v-if="activeDraftMentions.length"
            ref="mentionTags"
            class="composer-mentions"
            aria-label="已选择提醒对象"
          >
            <button
              v-for="mention in activeDraftMentions"
              :key="mention.uid"
              type="button"
              class="composer-mention"
              :aria-label="`移除对${mention.display_name}的提醒`"
              @click="removeMention(mention)"
            >
              @{{ mention.display_name }}
              <X :size="12" />
            </button>
          </div>
          <n-input
            :ref="setEditor"
            v-model:value="draft"
            :disabled="!chat.canWrite()"
            type="textarea"
            :autosize="{ minRows: 3, maxRows: 6 }"
            placeholder="分享此刻的想法…"
            :bordered="false"
            class="composer-input"
            @keydown="enter"
            @keyup="updateMentionQuery"
            @click="updateMentionQuery"
            @blur="mentionTrigger = null"
            @paste="paste"
          />
          <div class="composer-footer">
            <span v-if="uploading" role="status">文件上传中…</span>
            <span v-else class="composer-shortcuts">Enter 发送，Shift + Enter 换行</span>
            <n-button type="primary" :disabled="!canSendDraft || uploading" @click="send">
              <template #icon><Send :size="16" /></template>
              发送
            </n-button>
          </div>
        </div>
      </template>
      <div v-else class="welcome-screen">
        <div class="welcome-illustration" aria-hidden="true"></div>
        <h1>让交流自然发生</h1>
        <p>选择一段对话，或从通讯录开始聊天。</p>
        <n-button type="primary" size="large" @click="section = 'contacts'">
          <template #icon><Users :size="18" /></template>
          打开通讯录
        </n-button>
      </div>
    </main>
    <main v-show="section === 'contacts'" class="workspace-page contacts-workspace">
      <ContactsPanel
        @card="card"
        v-model:tab="contactsTab"
        @create-group="createGroup"
        v-if="contactsVisited"
        :active="section === 'contacts'"
        @chat="
          () => {
            section = 'chats'
            mobileChat = true
          }
        "
        @group="
          ($event) => {
            groupId = $event
            drawer = 'group'
          }
        "
      />
    </main>
    <main v-show="section === 'settings'" class="workspace-page">
      <div v-if="settingsVisited" class="settings-page">
        <div v-if="!walletOpen" class="panel-heading">
          <div>
            <span class="eyebrow">MAKE IT YOURS</span>
            <h1>
              个人设置
              <span class="heading-dot">.</span>
            </h1>
          </div>
        </div>
        <SettingsPanel
          v-show="!walletOpen"
          :active="section === 'settings' && !walletOpen"
          :refresh="settingsRevision"
          @card="card"
          @wallet="showWallet()"
        />
        <WalletPanel
          v-if="walletVisited"
          v-show="walletOpen"
          :active="section === 'settings' && walletOpen"
          :start-view="walletStartView"
          @resume="resumeFunding"
          @back="walletOpen = false"
        />
      </div>
    </main>
    <FundingDetailDialog @wallet="showWallet()" />
    <FundingComposeDialog
      v-if="fundingOpen"
      :key="`${fundingContext.kind}:${fundingContext.convId}`"
      v-bind="fundingContext"
      @close="fundingOpen = false"
      @wallet="showWallet('security')"
      @resume="resumeFunding"
    />
    <n-drawer
      :show="!!drawer"
      :width="480"
      placement="right"
      :trap-focus="false"
      @update:show="!$event && (drawer = '')"
    >
      <n-drawer-content
        :title="drawer === 'group' ? '群聊信息' : drawer === 'readers' ? '已读成员' : '置顶消息'"
        closable
      >
        <GroupPanel v-if="drawer === 'group'" :id="groupId" @left="drawer = ''" />
        <PagedList
          v-else-if="drawer === 'readers' && chat.selected"
          endpoint="api/history/reader_list"
          :item-key="(item) => item.uid"
          :query="{ ...chat.context(), msg_seq: readerSeq }"
        >
          <template #default="{ item }">
            <div class="setting-row">
              <Avatar :name="item.remark || item.nickname || '用户'" :src="item.avatar_small" />
              <div class="grow">
                <b>{{ item.remark || item.nickname || item.uid }}</b>
                <p>已读至消息 #{{ item.read_seq }}</p>
              </div>
              <Check :size="16" />
            </div>
          </template>
        </PagedList>
        <PagedList
          v-else-if="chat.selected"
          endpoint="api/history/pinned_list"
          :item-key="(item) => item.pin_id"
          :query="chat.context()"
          :refresh="pinnedVersion"
        >
          <template #default="{ item }">
            <div class="pinned-card">
              <div class="section-line">
                <span class="muted">
                  {{ sender(item.message).name }} · {{ timeLabel(item.pinned_ts, true) }}
                </span>
                <n-button text @click="messageAction('unpin', item.message)">取消置顶</n-button>
              </div>
              <MessageContent
                :message="item.message"
                @card="card"
                @inspect-forward="inspectForward"
              />
            </div>
          </template>
        </PagedList>
      </n-drawer-content>
    </n-drawer>
    <ActionDialog />
    <MessageAuditDialog
      v-if="showMessageAudit && chat.selected"
      @close="showMessageAudit = false"
    />
    <ForwardRecordDialog :message="forwardRecord" @close="forwardRecord = null" @card="card" />
    <ContactCardDialog
      v-if="cardTarget"
      :key="`${cardTarget.type}:${cardTarget.id}`"
      v-bind="cardTarget"
      @changed="settingsRevision++"
      @close="cardTarget = null"
      @chat="openCardConversation"
      @group="openCardGroup"
      @self="openCardSelf"
    />
    <ForwardDialog :messages="forwardMessages" @close="forwardMessages = null" />
  </div>
</template>
