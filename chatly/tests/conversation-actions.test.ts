// @vitest-environment happy-dom
import { beforeEach, afterEach, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref } from 'vue'
import { NMessageProvider, useMessage } from 'naive-ui'
import { api, type Session } from '../src/api/client'
import { chat } from '../src/stores/chat'
import type { Conversation, Message } from '../src/models/chat'
import { pb_msg } from '../src/api/contracts'
import { useChatActions } from '../src/composables/useChatActions'
import { useComposer } from '../src/composables/useComposer'
import { actionDialog, closeAction, submitAction } from '../src/composables/actions'

const conversation = (id: string) =>
  ({
    conversation: { conv_id: id, conv_type: 1 },
    settings: { conv_id: id },
    unread_count: 0,
  }) as Conversation
let unmount: (() => void) | undefined
function mount<T>(setup: () => T): T {
  let result!: T
  const child = defineComponent({
    setup() {
      result = setup()
      return () => h('div')
    },
  })
  const app = createApp({ render: () => h(NMessageProvider, null, { default: () => h(child) }) })
  const container = document.createElement('div')
  document.body.append(container)
  app.mount(container)
  unmount = () => app.unmount()
  return result
}
afterEach(() => {
  unmount?.()
  closeAction()
  chat.reset()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

it('does not offer or start normal message actions on a recalled placeholder', () => {
  chat.selected = conversation('90')
  const actions = mount(useChatActions)
  const recalled = {
    conv_id: '90',
    conv_type: 1,
    msg_seq: '7',
    msg_type: 1,
    status: pb_msg.MsgStatus.MSG_STATUS_REVOKED,
    body: '',
  } as Message
  const command = vi.spyOn(chat, 'command')
  expect(actions.messageMenu(recalled)).toEqual([])
  for (const action of [
    'reply',
    'copy',
    'update',
    'recall',
    'forward',
    'pin',
    'unpin',
    'readers',
    'delete',
  ])
    actions.messageAction(action, recalled)
  expect(actionDialog.show).toBe(false)
  expect(actions.reply.value).toBeNull()
  expect(actions.forwardMessages.value).toBeNull()
  expect(command).not.toHaveBeenCalled()
})

it('keeps an identical draft in another conversation when sending finishes late', async () => {
  chat.selected = conversation('90')
  chat.drafts = { '90': 'same text', '91': 'same text' }
  const composer = mount(() => useComposer(ref(null)))
  let finish!: (saved: boolean) => void
  vi.spyOn(chat, 'send').mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = resolve
      }),
  )
  const sending = composer.send()
  chat.selected = conversation('91')
  finish(true)
  await sending
  expect(chat.drafts['91']).toBe('same text')
})

it('clears only an unchanged draft after durable enqueue in the same scope', async () => {
  chat.selected = conversation('90')
  chat.drafts = { '90': 'sent text' }
  const composer = mount(() => useComposer(ref(null)))
  vi.spyOn(chat, 'send').mockResolvedValue(true)
  await composer.send()
  expect(chat.drafts['90']).toBe('')
})

it('allows sending a selected @ member without additional editor text', async () => {
  chat.selected = conversation('90')
  chat.selected.conversation.conv_type = 2
  chat.draftMentions = { '90': [{ uid: '43', display_name: '小林' }] }
  const composer = mount(() => useComposer(ref(null)))
  const send = vi.spyOn(chat, 'send').mockResolvedValue(true)
  expect(composer.canSendDraft.value).toBe(true)
  await composer.send()
  expect(send).toHaveBeenCalledWith(
    '@小林',
    6,
    JSON.stringify({
      content: '@小林',
      mentions: [{ uid: '43', display_name: '小林', offset: 0, length: 3 }],
    }),
    undefined,
  )
  expect(composer.canSendDraft.value).toBe(false)
})

it('starts an inline @ at the caret and keeps Escape from reopening suggestions', async () => {
  chat.selected = conversation('90')
  chat.selected.conversation.conv_type = 2
  chat.drafts = { '90': '你好 ' }
  const composer = mount(() => useComposer(ref(null)))
  const textarea = {
    selectionStart: 3,
    selectionEnd: 3,
    setSelectionRange(start: number, end: number) {
      this.selectionStart = start
      this.selectionEnd = end
    },
  }
  composer.editor.value = { textareaElRef: textarea, focus: vi.fn() } as never
  await composer.beginMention()
  expect(composer.draft.value).toBe('你好 @')
  expect(composer.mentionTrigger.value).toEqual({ start: 3, end: 4, query: '' })
  const escape = new KeyboardEvent('keydown', { key: 'Escape', cancelable: true })
  composer.enter(escape)
  expect(escape.defaultPrevented).toBe(true)
  composer.updateMentionQuery()
  expect(composer.mentionTrigger.value).toBeNull()
  chat.drafts['91'] = '你好 @'
  chat.selected = conversation('91')
  chat.selected.conversation.conv_type = 2
  await nextTick()
  textarea.selectionStart = 4
  textarea.selectionEnd = 4
  composer.updateMentionQuery()
  expect(composer.mentionTrigger.value).toEqual({ start: 3, end: 4, query: '' })
  chat.selected = conversation('90')
  chat.selected.conversation.conv_type = 2
  await nextTick()
  chat.drafts['90'] = '你好'
  textarea.selectionStart = 2
  textarea.selectionEnd = 2
  await composer.beginMention()
  expect(composer.draft.value).toBe('你好 @')
  expect(composer.mentionTrigger.value).toEqual({ start: 3, end: 4, query: '' })
})

it('does not open or edit @ suggestions after the group becomes read-only', async () => {
  chat.selected = conversation('90')
  chat.selected.conversation.conv_type = 2
  chat.drafts = { '90': '你好 @' }
  const composer = mount(() => useComposer(ref(null)))
  const textarea = {
    selectionStart: 4,
    selectionEnd: 4,
    setSelectionRange: vi.fn(),
  }
  composer.editor.value = { textareaElRef: textarea, focus: vi.fn() } as never
  composer.updateMentionQuery()
  expect(composer.mentionTrigger.value).toEqual({ start: 3, end: 4, query: '' })
  chat.selected.conversation.conv_status = 1
  await nextTick()
  expect(composer.canSendDraft.value).toBe(false)
  await composer.beginMention()
  expect(composer.draft.value).toBe('你好 @')
  expect(composer.mentionTrigger.value).toBeNull()
})

it('keeps member chips above the editor and removes selected @ text below', async () => {
  chat.selected = conversation('90')
  chat.selected.conversation.conv_type = 2
  chat.drafts = { '90': '开会' }
  chat.draftMentions = { '90': [{ uid: '43', display_name: '甲' }] }
  const composer = mount(() => useComposer(ref(null)))
  const textarea = {
    selectionStart: 0,
    selectionEnd: 0,
    setSelectionRange(start: number, end: number) {
      this.selectionStart = start
      this.selectionEnd = end
    },
  }
  composer.editor.value = { textareaElRef: textarea, focus: vi.fn() } as never
  await composer.beginMention()
  expect(composer.draft.value).toBe('@开会')
  expect(chat.draftMentions['90']).toEqual([{ uid: '43', display_name: '甲' }])
  await composer.selectMention({ uid: '44', name: '乙' })
  expect(composer.draft.value).toBe('开会')
  expect(composer.activeDraftMentions.value).toEqual([
    { uid: '43', display_name: '甲' },
    { uid: '44', display_name: '乙' },
  ])
  composer.removeMention(composer.activeDraftMentions.value[1]!)
  expect(composer.draft.value).toBe('开会')
  expect(composer.activeDraftMentions.value).toEqual([{ uid: '43', display_name: '甲' }])
})

it('does not clear the newly selected history when an old clear request finishes', async () => {
  chat.selected = conversation('90')
  const actions = mount(useChatActions)
  let finish!: () => void
  const request = vi.spyOn(api, 'call').mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = () => resolve({} as never)
      }),
  )
  vi.spyOn(chat, 'refreshConversations').mockResolvedValue(undefined)
  const clear = vi.spyOn(chat, 'clearMessages')
  await actions.conversationAction('clear')
  const running = submitAction()
  chat.selected = conversation('91')
  finish()
  await running
  expect(request).toHaveBeenCalledWith('api/conversation/clear', { conv_id: '90', conv_type: 1 })
  expect(clear).not.toHaveBeenCalled()
  expect(chat.refreshConversations).toHaveBeenCalledWith(['90'])
})

it('retires rich-message forms when the conversation changes', async () => {
  chat.selected = conversation('90')
  const composer = mount(() => useComposer(ref(null)))
  const send = vi.spyOn(chat, 'send').mockResolvedValue(true)
  composer.share('link')
  const oldSubmit = actionDialog.action!.submit
  chat.selected = conversation('91')
  expect(actionDialog.show).toBe(false)
  await expect(oldSubmit({ url: 'https://example.com' })).rejects.toThrow('操作对象已变化')
  expect(send).not.toHaveBeenCalled()
})

it('shares only a selected contact card with a public name instead of a private remark', async () => {
  chat.selected = conversation('90')
  chat.friends = [
    { friend_uid: '9007199254740993', nickname: '公开昵称', remark: '我的私密备注' },
  ] as never
  chat.profiles = { '9007199254740993': { nickname: '最新昵称', bio: '公开签名' } as never }
  const composer = mount(() => useComposer(ref(null)))
  const send = vi.spyOn(chat, 'send').mockResolvedValue(true)
  composer.share('card')
  expect(actionDialog.action?.fields.map((item) => item.type)).toEqual(['contact_card'])
  expect(await submitAction()).toBe(false)
  actionDialog.values.target = 'friend:9007199254740993'
  expect(await submitAction()).toBe(true)
  expect(send).toHaveBeenCalledWith(
    '[名片]',
    8,
    JSON.stringify({
      card_type: pb_msg.CardType.CARD_TYPE_USER,
      target_id: '9007199254740993',
      display_name: '最新昵称',
      description: '公开签名',
    }),
  )
})

it('shares a selected group card and rejects a contact removed before submission', async () => {
  chat.selected = conversation('90')
  chat.groups = [
    { conv_id: '9007199254740995', conv_type: 2, conv_name: '研发群', about: '项目交流' },
  ] as never
  const composer = mount(() => useComposer(ref(null)))
  const send = vi.spyOn(chat, 'send').mockResolvedValue(true)
  composer.share('card')
  actionDialog.values.target = 'group:9007199254740995'
  expect(await submitAction()).toBe(true)
  expect(send).toHaveBeenCalledWith(
    '[名片]',
    8,
    JSON.stringify({
      card_type: pb_msg.CardType.CARD_TYPE_GROUP,
      target_id: '9007199254740995',
      display_name: '研发群',
      description: '项目交流',
    }),
  )
  composer.share('card')
  actionDialog.values.target = 'group:9007199254740995'
  chat.groups = []
  expect(await submitAction()).toBe(false)
  expect(actionDialog.error).toContain('请选择通讯录中的好友或群聊')
  expect(send).toHaveBeenCalledTimes(1)
})

it('rejects delayed uploads after switching away and back to the same conversation', async () => {
  chat.selected = conversation('90')
  const composer = mount(() => useComposer(ref(null)))
  let finish!: () => void
  vi.spyOn(api, 'call').mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = () =>
          resolve({ resource_id: 'resource', size_bytes: 3, mime_type: 'text/plain' } as never)
      }),
  )
  const send = vi.spyOn(chat, 'send').mockResolvedValue(true)
  const running = composer.sendAttachment(new File(['abc'], 'test.txt', { type: 'text/plain' }))
  chat.selected = conversation('91')
  chat.selected = conversation('90')
  finish()
  await running
  expect(send).not.toHaveBeenCalled()
})

it('closes the independent message card when changing conversations', () => {
  chat.selected = conversation('90')
  const actions = mount(useChatActions)
  const request = vi.spyOn(api, 'call')
  actions.card('42', 1)
  expect(actions.cardTarget.value).toEqual({ id: '42', type: 1 })
  chat.selected = conversation('91')
  expect(actions.cardTarget.value).toBeNull()
  expect(actionDialog.show).toBe(false)
  expect(request).not.toHaveBeenCalled()
})

it('opens the current friend card from the conversation header without a generic edit dialog', () => {
  chat.selected = conversation('90')
  chat.friends = [{ friend_uid: '42', conv_id: '90' }] as never
  const actions = mount(useChatActions)
  actions.openInfo()
  expect(actions.cardTarget.value).toEqual({ id: '42', type: 1 })
  expect(actionDialog.show).toBe(false)
})

it('routes only supported card types and positive IDs to the independent detail', () => {
  chat.selected = conversation('90')
  const actions = mount(useChatActions)
  for (const [id, type] of [
    ['0', 1],
    ['-1', 1],
    ['42', 9],
  ] as const)
    actions.card(id, type)
  expect(actions.cardTarget.value).toBeNull()
  actions.card('42', 1)
  expect(actions.cardTarget.value).toEqual({ id: '42', type: 1 })
  actions.card('90', 2)
  expect(actions.cardTarget.value).toEqual({ id: '90', type: 2 })
})

it('ignores unsupported menu actions instead of constructing an API path', async () => {
  chat.selected = conversation('90')
  const actions = mount(useChatActions)
  const request = vi.spyOn(api, 'call')
  await actions.conversationAction('unsupported')
  actions.messageAction('unsupported', { conv_id: '90', conv_type: 1, msg_seq: '5' } as never)
  expect(request).not.toHaveBeenCalled()
  expect(actionDialog.show).toBe(false)
})

it.each(['recall', 'delete', 'pin', 'unpin'])(
  'dispatches the %s message command with its original target',
  async (action) => {
    chat.selected = conversation('90')
    const actions = mount(useChatActions)
    const request = vi.spyOn(api, 'call').mockResolvedValue({ accepted: true } as never)
    actions.messageAction(action, { conv_id: '90', conv_type: 1, msg_seq: '5' } as never)
    await submitAction()
    expect(request).toHaveBeenCalledWith(
      `api/msg/${action}`,
      expect.objectContaining({ conv_id: '90', conv_type: 1, msg_seq: '5' }),
    )
  },
)

beforeEach(() => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42', session_id: '1' } as Session)
  vi.spyOn(chat, 'command').mockImplementation((endpoint, request) => api.call(endpoint, request))
})

it.each(['pin', 'unpin', 'mute', 'unmute'])(
  'applies %s to the requested row without selecting it',
  async (action) => {
    chat.selected = conversation('90')
    const row = conversation('9007199254740993')
    row.conversation.conv_type = 2
    const actions = mount(useChatActions)
    const request = vi.spyOn(api, 'call').mockResolvedValue({} as never)
    const refresh = vi.spyOn(chat, 'refreshConversations').mockResolvedValue()
    const running = actions.changeSetting(action, row)
    await actions.changeSetting(action, row)
    await running
    expect(request).toHaveBeenCalledExactlyOnceWith('api/conversation/' + action, {
      conv_id: '9007199254740993',
      conv_type: 2,
    })
    expect(refresh).toHaveBeenCalledExactlyOnceWith(['9007199254740993'])
    expect(chat.selected.conversation.conv_id).toBe('90')
    expect(actions.pendingSettings.value.size).toBe(0)
  },
)

it('keeps settings unchanged on rejection and allows retry from the header', async () => {
  chat.selected = conversation('90')
  const actions = mount(useChatActions)
  const request = vi
    .spyOn(api, 'call')
    .mockRejectedValueOnce(new Error('denied'))
    .mockResolvedValue({} as never)
  const refresh = vi.spyOn(chat, 'refreshConversations').mockResolvedValue()
  await actions.conversationAction('mute')
  expect(refresh).not.toHaveBeenCalled()
  expect(actions.conversationMenu.value[1]?.key).toBe('mute')
  await actions.conversationAction('mute')
  expect(request).toHaveBeenCalledTimes(2)
  expect(refresh).toHaveBeenCalledExactlyOnceWith(['90'])
})

it.each(['write', 'refresh'] as const)(
  'ignores late %s failures after the same user signs in again',
  async (stage) => {
    const { actions, toast } = mount(() => ({ actions: useChatActions(), toast: useMessage() }))
    const error = vi.spyOn(toast, 'error')
    const success = vi.spyOn(toast, 'success')
    const nextLogin = async () => {
      vi.mocked(api.sessions.read).mockReturnValue({ uid: '42', session_id: '2' } as Session)
      throw new Error('会话已变更')
    }
    const write = vi.spyOn(api, 'call').mockResolvedValue({} as never)
    const refresh = vi.spyOn(chat, 'refreshConversations').mockResolvedValue()
    if (stage === 'write') write.mockImplementationOnce(nextLogin)
    else refresh.mockImplementationOnce(nextLogin)
    await actions.changeSetting('mute', conversation('90'))
    expect(refresh).toHaveBeenCalledTimes(stage === 'write' ? 0 : 1)
    expect(error).not.toHaveBeenCalled()
    expect(success).not.toHaveBeenCalled()
    expect(actions.pendingSettings.value.size).toBe(0)
  },
)

it('does not refresh a new login after a late successful setting write', async () => {
  const actions = mount(useChatActions)
  vi.spyOn(api, 'call').mockImplementationOnce(async () => {
    vi.mocked(api.sessions.read).mockReturnValue({ uid: '42', session_id: '2' } as Session)
    return {} as never
  })
  const refresh = vi.spyOn(chat, 'refreshConversations').mockResolvedValue()
  await actions.changeSetting('pin', conversation('90'))
  expect(refresh).not.toHaveBeenCalled()
})

it('keeps a setting update across token rotation and switching chats', async () => {
  chat.selected = conversation('90')
  const { actions, toast } = mount(() => ({ actions: useChatActions(), toast: useMessage() }))
  const success = vi.spyOn(toast, 'success')
  vi.spyOn(api, 'call').mockImplementationOnce(async () => {
    chat.selected = conversation('91')
    vi.mocked(api.sessions.read).mockReturnValue({
      uid: '42',
      session_id: '1',
      access_token: 'rotated',
    } as Session)
    return {} as never
  })
  const refresh = vi.spyOn(chat, 'refreshConversations').mockResolvedValue()
  await actions.conversationAction('pin')
  expect(refresh).toHaveBeenCalledExactlyOnceWith(['90'])
  expect(success).toHaveBeenCalledWith('已置顶会话')
})

it('closes forwarded record inspection on recall or conversation changes', async () => {
  chat.selected = conversation('90')
  const actions = mount(useChatActions)
  const record = {
    conv_id: '90',
    conv_type: 1,
    msg_seq: '7',
    srv_msg_id: '100',
    msg_type: 7,
    status: 0,
    change_seq: '7',
    body: JSON.stringify({ title: 'records', items: [] }),
  } as Message
  chat.history.records = [record]
  actions.inspectForward(record)
  expect(actions.forwardRecord.value?.srv_msg_id).toBe('100')
  chat.history.records = [{ ...record, status: 1 }]
  await nextTick()
  expect(actions.forwardRecord.value).toBeNull()
  chat.history.records = [record]
  actions.inspectForward(record)
  chat.selected = conversation('91')
  await nextTick()
  expect(actions.forwardRecord.value).toBeNull()
})
