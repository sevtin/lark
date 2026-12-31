import { afterEach, expect, it, vi } from 'vitest'
import { chat } from '../src/stores/chat'
import { notifications } from '../src/stores/notifications'
import { api } from '../src/api/client'
import { readChatCache, writeChatCachePage } from '../src/models/chat-cache'
import type { Conversation } from '../src/models/chat'

vi.mock('../src/models/message-repository', () => ({
  MessageRepository: class {
    async drafts() {
      return {}
    }
    async draftMentions() {
      return {}
    }
    async outgoing() {
      return []
    }
    async verifyEpoch() {}
    async states() {
      return []
    }
    async state() {
      return undefined
    }
    async reset() {}
  },
}))
vi.mock('../src/models/chat-cache', () => ({
  claimChatCache: vi.fn().mockResolvedValue('window'),
  markChatCacheRead: vi.fn(),
  ChatCacheSupersededError: class extends Error {},
  readChatCache: vi.fn(),
  writeChatCachePage: vi.fn().mockResolvedValue(undefined),
  deleteChatCache: vi.fn(),
}))

afterEach(() => {
  chat.reset()
  vi.restoreAllMocks()
  vi.clearAllMocks()
})
function setup() {
  vi.spyOn(chat as any, 'installMessageServices').mockResolvedValue(undefined)
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42', session_id: '1' } as never)
  vi.spyOn(chat, 'loadSocial').mockResolvedValue(undefined)
  const item = {
    conversation: { conv_id: '9', conv_type: 2, member_ver: '3' },
    settings: { member_status: 0 },
    unread_count: 0,
  } as Conversation
  chat.conversations = [item]
  ;(chat as any).syncToken = 'previous'
  ;(chat as any).activityCursor = '0:0'
  chat.selected = item
  return item
}
it('makes a removed group read-only immediately and prevents sends and retries', async () => {
  setup()
  const request = vi.spyOn(api, 'call').mockRejectedValue(new Error('not a member'))
  chat.pending = [
    {
      id: 'retry',
      conv_id: '9',
      conv_type: 2,
      state: 'failed',
      body: '{}',
      text: '',
      msg_type: 1,
      sent_ts: 0,
    },
  ]
  chat.receiveEvent({
    id: '100',
    kind: 'group_member_removed',
    conv_id: '9',
    member_uid: '42',
    member_ver: '4',
  })
  expect(chat.canWrite()).toBe(false)
  expect(chat.selected?.settings.member_status).toBe(2)
  await chat.send('blocked')
  await chat.transmit('retry')
  expect(chat.pending[0]?.state).toBe('failed')
  expect(request.mock.calls.some(([endpoint]) => endpoint === 'api/msg/send')).toBe(false)
})
it('ignores an old removal after rejoining and notifications for other users', () => {
  const item = setup()
  item.conversation.member_ver = '8'
  chat.receiveEvent({
    id: '101',
    kind: 'group_member_removed',
    conv_id: '9',
    member_uid: '42',
    member_ver: '4',
  })
  expect(chat.canWrite()).toBe(true)
  chat.receiveEvent({
    id: '102',
    kind: 'group_member_removed',
    conv_id: '9',
    member_uid: '99',
    member_ver: '9',
  })
  expect(chat.canWrite()).toBe(true)
})
it('refreshes each request list once for duplicate event IDs', async () => {
  setup()
  const refresh = vi.spyOn(notifications, 'changed').mockResolvedValue(undefined)
  const event = { id: '103', kind: 'friend_request' as const, request_id: '8', receiver_uid: '42' }
  chat.receiveEvent(event)
  chat.receiveEvent(event)
  expect(refresh).toHaveBeenCalledTimes(1)
  expect(refresh).toHaveBeenCalledWith('friend')
})

it('restores writing only when current membership confirms a newer rejoin', async () => {
  setup()
  vi.spyOn(chat, 'refreshConversations').mockResolvedValue(undefined)
  vi.spyOn(api, 'call').mockResolvedValue({ member_status: 0, member_ver: '8' } as never)
  chat.receiveEvent({
    id: '104',
    kind: 'group_member_removed',
    conv_id: '9',
    member_uid: '42',
    member_ver: '4',
  })
  expect(chat.canWrite()).toBe(false)
  await vi.waitFor(() => expect(chat.canWrite()).toBe(true))
  expect(chat.selected?.settings.member_status).toBe(0)
})

it.each(['refresh', 'sync'])(
  'keeps a late %s response read-only in memory and persisted cache',
  async (mode) => {
    const item = setup()
    const stale = JSON.parse(JSON.stringify(item))
    let finish!: (value: never) => void
    vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      if (endpoint === 'api/conversation/sync')
        return { changed_ids: ['9'], sync_token: 'baseline', has_more: false, full: false } as never
      if (endpoint === 'api/conversation/list' && 'limit' in (params || {}))
        return { items: [], next_cursor: '0:0', has_more: false } as never
      if (endpoint === 'api/conversation/details')
        return await new Promise<never>((resolve) => {
          finish = resolve
        })
      throw new Error('not a member')
    })
    const refreshing = mode === 'sync' ? chat.loadConversations() : chat.refreshConversations(['9'])
    await vi.waitFor(() => expect(finish).toBeTypeOf('function'))
    chat.receiveEvent({
      id: '105',
      kind: 'group_member_removed',
      conv_id: '9',
      member_uid: '42',
      member_ver: '4',
    })
    finish({ items: [stale], removed_ids: [] } as never)
    await refreshing
    expect(chat.selected?.settings.member_status).toBe(2)
    expect(chat.canWrite()).toBe(false)
    const calls = vi.mocked(writeChatCachePage).mock.calls
    const persisted = JSON.parse(
      JSON.stringify(calls.filter(([, page]) => page.items.length > 0).at(-1)![1].items[0]),
    ) as Conversation
    expect(persisted.settings.member_status).toBe(2)
    expect(persisted.conversation.member_ver).toBe('4')
    chat.reset()
    chat.selected = persisted
    expect(chat.canWrite()).toBe(false)
  },
)

it('restores the removal version from cache and accepts only a newer rejoin', async () => {
  const item = setup()
  item.settings.member_status = 2
  item.conversation.member_ver = '4'
  vi.mocked(readChatCache).mockResolvedValue({
    conversations: [item],
    friends: [],
    groups: [],
    syncToken: '',
    unread: '0',
  })
  vi.spyOn(chat, 'loadConversations').mockResolvedValue(undefined)
  vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/user/detail') return { uid: '42' } as never
    if (endpoint === 'api/conversation/details')
      return {
        items: [
          {
            ...item,
            conversation: { ...item.conversation, member_ver: '3' },
            settings: { member_status: 0 },
          },
        ],
        removed_ids: [],
      } as never
    return { items: [] } as never
  })
  await chat.start()
  expect(chat.removedGroups['9']).toBe('4')
  await chat.refreshConversations(['9'])
  chat.selected = chat.conversations[0]!
  expect(chat.canWrite()).toBe(false)
  vi.mocked(api.call).mockResolvedValue({
    items: [
      {
        ...item,
        conversation: { ...item.conversation, member_ver: '5' },
        settings: { member_status: 0 },
      },
    ],
    removed_ids: [],
  } as never)
  await chat.refreshConversations(['9'])
  expect(chat.canWrite()).toBe(true)
  expect(chat.removedGroups['9']).toBeUndefined()
})
