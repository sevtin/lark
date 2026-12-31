import { ref, computed, watch } from 'vue'
import { useMessage } from 'naive-ui'
import { api, sameSession } from '../api/client'
import { pb_msg } from '../api/contracts'
import { chat } from '../stores/chat'
import { field } from './actions'
import { ContactCardType, type ContactCardSnapshot } from '../models/contact'
import { canForwardMessage, useMessageSelection } from './useMessageSelection'
import { useActionScope } from './useActionScope'
import { conversationSettingsMenu } from '../models/conversation-list'
import { bodyOf, preview, type Conversation, type Message } from '../models/chat'

type SettingCommand = 'pin' | 'unpin' | 'mute' | 'unmute'
const settingCommands = new Map<
  string,
  { endpoint: `api/conversation/${SettingCommand}`; success: string }
>([
  ['pin', { endpoint: 'api/conversation/pin', success: '已置顶会话' }],
  ['unpin', { endpoint: 'api/conversation/unpin', success: '已取消置顶' }],
  ['mute', { endpoint: 'api/conversation/mute', success: '已开启消息免打扰' }],
  ['unmute', { endpoint: 'api/conversation/unmute', success: '已关闭消息免打扰' }],
])

type MessageCommand = 'recall' | 'delete' | 'pin' | 'unpin'
interface MessageCommandDefinition {
  endpoint: `api/msg/${MessageCommand}`
  title: string
  danger?: boolean
  description?: string
}
const messageCommands = new Map<string, MessageCommandDefinition>([
  ['recall', { endpoint: 'api/msg/recall', title: '撤回消息', danger: true }],
  [
    'delete',
    {
      endpoint: 'api/msg/delete',
      title: '仅为我删除',
      danger: true,
      description: '此消息仅从你自己的记录中删除。',
    },
  ],
  ['pin', { endpoint: 'api/msg/pin', title: '置顶消息' }],
  ['unpin', { endpoint: 'api/msg/unpin', title: '取消置顶' }],
])

/** Message and conversation commands, composed into the app shell. */
export function useChatActions() {
  const { openAction, captureScope } = useActionScope(
    () => `${chat.selected?.conversation.conv_id}:${chat.canWrite()}`,
  )
  const { captureScope: captureSettingScope } = useActionScope(() => chat.authenticated)
  const toast = useMessage(),
    unreadLoading = ref(false),
    drawer = ref(''),
    groupId = ref(''),
    readerSeq = ref(''),
    reply = ref<Message | null>(null),
    showSearch = ref(false),
    pinnedVersion = ref(0),
    forwardRecord = ref<Message | null>(null),
    cardTarget = ref<{ id: string; type: ContactCardType; snapshot?: ContactCardSnapshot } | null>(
      null,
    )
  const selection = useMessageSelection()
  function inspectForward(message: Message) {
    if (
      message.msg_type === pb_msg.MsgType.MSG_TYPE_MERGE_FORWARD &&
      message.status === pb_msg.MsgStatus.MSG_STATUS_NORMAL
    )
      forwardRecord.value = { ...message }
  }
  watch(
    () =>
      `${chat.authenticated}:${chat.uid}:${api.sessions.read()?.session_id}:${chat.selected?.conversation.conv_id}:${chat.canWrite()}`,
    () => {
      forwardRecord.value = null
      cardTarget.value = null
    },
    { flush: 'sync' },
  )
  watch(
    () =>
      forwardRecord.value &&
      chat.messages.find((message) => message.srv_msg_id === forwardRecord.value!.srv_msg_id)
        ?.status,
    (status) => {
      if (status === pb_msg.MsgStatus.MSG_STATUS_REVOKED) forwardRecord.value = null
    },
    { flush: 'sync' },
  )
  const pendingSettings = ref(new Set<string>())
  const conversationMenu = computed(() => [
    ...(chat.selected
      ? conversationSettingsMenu(
          chat.selected,
          chat.isMuted(chat.selected),
          pendingSettings.value.has(chat.selected.conversation.conv_id),
        )
      : []),
    { label: '标记未读', key: 'mark_unread' },
    { type: 'divider', key: 'divider' },
    { label: '置顶消息', key: 'pinned' },
    { label: '搜索聊天记录', key: 'search' },
    { label: '清空聊天记录', key: 'clear' },
  ])
  async function changeSetting(action: string, item: Conversation) {
    const command = settingCommands.get(action)
    if (!command) return
    const { conv_id, conv_type } = item.conversation
    if (pendingSettings.value.has(conv_id)) return
    const session = api.sessions.read()
    const isActive = captureSettingScope()
    const isCurrent = () => isActive() && sameSession(session, api.sessions.read())
    pendingSettings.value.add(conv_id)
    let saved = false
    try {
      await api.call(command.endpoint, { conv_id, conv_type })
      if (!isCurrent()) return
      saved = true
      await chat.refreshConversations([conv_id])
      if (isCurrent()) toast.success(command.success)
    } catch (error) {
      if (isCurrent())
        toast.error(saved ? '设置已保存，会话刷新失败，请重新同步' : (error as Error).message)
    } finally {
      pendingSettings.value.delete(conv_id)
    }
  }
  async function conversationAction(action: string) {
    if (!chat.selected) return
    if (settingCommands.has(action)) return changeSetting(action, chat.selected)
    if (action === 'pinned') {
      drawer.value = 'pinned'
      return
    }
    if (action === 'search') {
      showSearch.value = !showSearch.value
      return
    }
    if (action !== 'clear' && action !== 'mark_unread') return
    const endpoint = action === 'clear' ? 'api/conversation/clear' : 'api/conversation/mark_unread'
    const context = chat.context()
    const isCurrent = captureScope()
    const perform = async () => {
      await api.call(endpoint, context)
      if (action === 'clear') {
        await chat.invalidateHistory(context.conv_id)
        if (isCurrent()) chat.clearMessages()
      }
      await chat.refreshConversations([context.conv_id])
    }
    if (action === 'clear')
      openAction({
        title: '清空聊天记录',
        description: '仅清空你自己的聊天记录，此操作不可恢复。',
        danger: true,
        fields: [],
        submit: perform,
      })
    else
      try {
        await perform()
        toast.success('会话已更新')
      } catch (e) {
        toast.error((e as Error).message)
      }
  }
  async function queryUnreadCount() {
    if (unreadLoading.value) return
    unreadLoading.value = true
    const isCurrent = captureScope()
    try {
      const data = await api.call('api/conversation/unread_count')
      if (!isCurrent()) return
      openAction({
        title: '未读消息总数',
        description: `当前显示 ${data.unread_count} 条未读消息。`,
        fields: [],
        submitLabel: '知道了',
        submit: async () => {},
      })
    } catch (error) {
      if (isCurrent()) toast.error((error as Error).message)
    } finally {
      unreadLoading.value = false
    }
  }
  function messageMenu(m: Message) {
    if (m.status === pb_msg.MsgStatus.MSG_STATUS_REVOKED) return []
    if (!chat.canWrite(m.conv_id)) return [{ label: '复制', key: 'copy' }]
    if (m.msg_type === 11 || (m.msg_type >= 12 && m.msg_type <= 17))
      return [{ label: '仅为我删除', key: 'delete' }]
    const own = m.sender_uid === chat.uid
    return [
      { label: '回复', key: 'reply' },
      { label: '复制', key: 'copy' },
      ...(own && m.msg_type === 1 ? [{ label: '编辑', key: 'update' }] : []),
      ...(own ? [{ label: '撤回', key: 'recall' }] : []),
      ...(canForwardMessage(m)
        ? [
            { label: '转发', key: 'forward' },
            { label: '多选', key: 'select' },
          ]
        : []),
      { label: '置顶消息', key: 'pin' },
      { label: '取消消息置顶', key: 'unpin' },
      { label: '查看已读成员', key: 'readers' },
      { label: '仅为我删除', key: 'delete' },
    ]
  }
  function messageAction(action: string, m: Message) {
    if (m.status === pb_msg.MsgStatus.MSG_STATUS_REVOKED) {
      toast.warning('消息已撤回，无法执行此操作')
      return
    }
    if (action !== 'copy' && !chat.canWrite(m.conv_id)) {
      toast.warning('当前会话无法执行此操作')
      return
    }
    if (
      m.msg_type >= 12 &&
      m.msg_type <= 17 &&
      ['reply', 'recall', 'update', 'forward', 'select'].includes(action)
    ) {
      toast.warning('资金消息不支持该操作')
      return
    }
    if (action === 'reply') {
      reply.value = m
      return
    }
    if (action === 'copy') {
      navigator.clipboard
        .writeText(preview(m))
        .then(() => toast.success('已复制'))
        .catch(() => toast.error('无法访问剪贴板'))
      return
    }
    if (action === 'readers') {
      readerSeq.value = m.msg_seq
      drawer.value = 'readers'
      return
    }
    const context = {
      conv_id: m.conv_id,
      conv_type: m.conv_type,
      msg_seq: m.msg_seq,
      request_uuid: crypto.randomUUID(),
    }
    if (action === 'forward' || action === 'select') {
      if (!canForwardMessage(m)) return
      if (action === 'forward') selection.forwardMessages.value = [{ ...m }]
      else {
        selection.selectingMessages.value = true
        selection.toggleMessage(m)
      }
      return
    }
    if (action === 'update') {
      openAction({
        title: '编辑消息',
        fields: [field('content', '消息内容', 'textarea', true)],
        initial: { content: bodyOf(m).content },
        submit: async (v) => {
          await chat.command('api/msg/update', {
            ...context,
            expected_change_seq: m.change_seq,
            body: JSON.stringify({ content: v.content }),
          })
        },
      })
      return
    }
    const command = messageCommands.get(action)
    if (!command) return
    const isCurrent = captureScope()
    openAction({
      title: command.title,
      description: command.description,
      fields: [],
      danger: command.danger,
      submit: async () => {
        await chat.command(command.endpoint, context)
        if (!isCurrent()) return
        pinnedVersion.value++
        toast.info('操作已接收，等待同步')
      },
    })
  }
  function card(id: string, type: number, snapshot?: ContactCardSnapshot) {
    if (
      !/^[1-9]\d*$/.test(id) ||
      (type !== ContactCardType.Person && type !== ContactCardType.Group)
    )
      return
    cardTarget.value = snapshot ? { id, type, snapshot } : { id, type }
  }
  function openInfo() {
    if (chat.selected?.conversation.conv_type === 2) {
      groupId.value = chat.selected.conversation.conv_id
      drawer.value = 'group'
    } else {
      const friend = chat.friends.find((f) => f.conv_id === chat.selected?.conversation.conv_id)
      if (friend) void card(friend.friend_uid, 1)
    }
  }

  return {
    drawer,
    groupId,
    readerSeq,
    reply,
    showSearch,
    pinnedVersion,
    ...selection,
    forwardRecord,
    inspectForward,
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
  }
}
