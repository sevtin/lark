// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { chat } from '../src/stores/chat'
import { notifications } from '../src/stores/notifications'
import { api, ApiError } from '../src/api/client'
import {
  readChatCache,
  writeChatCachePage,
  deleteChatCache,
  type ChatCache,
} from '../src/models/chat-cache'
import type { Conversation } from '../src/models/chat'
import type { dto_friend, dto_group } from '../src/api/contracts'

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
  markChatCacheRead: vi.fn().mockResolvedValue(undefined),
  ChatCacheSupersededError: class extends Error {},
  readChatCache: vi.fn(),
  writeChatCachePage: vi.fn(),
  deleteChatCache: vi.fn(),
}))
const friend = (id: string, deleted_ts = 0) =>
  ({
    friend_uid: id,
    conv_id: id,
    ver: id,
    deleted_ts,
    nickname: `昵称${id}`,
    avatar_small: '',
  }) as dto_friend.Friend
const conversation = (id: string) =>
  ({ conversation: { conv_id: id, conv_type: 1 }, settings: {}, unread_count: 0 }) as Conversation
const group = (id: string) => ({ conv_id: id }) as dto_group.Conversation
const empty = (): ChatCache => ({
  friends: [],
  groups: [],
  conversations: [],
  syncToken: '',
  unread: '0',
})
beforeEach(() => {
  vi.spyOn(chat as any, 'installMessageServices').mockResolvedValue(undefined)
  vi.mocked(readChatCache).mockResolvedValue(undefined)
  vi.mocked(writeChatCachePage).mockResolvedValue()
  vi.mocked(deleteChatCache).mockResolvedValue()
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
})
afterEach(() => {
  chat.reset()
  vi.restoreAllMocks()
  vi.clearAllMocks()
})

describe('persisted list synchronization', () => {
  it('stops automatic activity discovery after three failures and allows manual recovery', async () => {
    Object.assign(chat, {
      authenticated: true,
      syncToken: 'previous',
      activityCursor: '',
      messageSync: { resume: vi.fn(), stop: vi.fn() },
    })
    let available = false
    const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
      if (endpoint === 'api/conversation/list') {
        if (!available) throw new ApiError(1702, 'json: unknown field "recent_first"')
        return { items: [], latest_cursor: '0:0', next_cursor: '0:0', has_more: false } as never
      }
      if (endpoint === 'api/conversation/sync')
        return { changed_ids: [], sync_token: 'next', full: false, has_more: false } as never
      throw new Error('unexpected request')
    })

    for (let attempt = 0; attempt < 4; attempt++) await chat.sync(false)

    expect(
      request.mock.calls.filter(([endpoint]) => endpoint === 'api/conversation/list'),
    ).toHaveLength(3)
    expect(chat.automaticConversationListRetriesExhausted).toBe(true)
    expect(chat.error).toContain('recent_first')

    vi.spyOn(chat, 'loadSocial').mockResolvedValue()
    vi.spyOn(notifications, 'refreshAll').mockResolvedValue([undefined, undefined])
    await chat.sync()
    expect(
      request.mock.calls.filter(([endpoint]) => endpoint === 'api/conversation/list'),
    ).toHaveLength(3)

    available = true
    await chat.sync(true, true)

    expect(chat.automaticConversationListRetriesExhausted).toBe(false)
    expect((chat as any).activityCursor).toBe('0:0')
  })

  it('restarts activity discovery when a previous list attempt left no cursor', async () => {
    const calls: string[] = []
    Object.assign(chat, {
      authenticated: true,
      syncToken: 'previous',
      activityCursor: '',
      messageSync: { resume: vi.fn(), stop: vi.fn() },
    })
    vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      calls.push(endpoint)
      if (endpoint === 'api/conversation/sync')
        return { changed_ids: [], sync_token: 'next', full: false, has_more: false } as never
      if (endpoint === 'api/conversation/list') {
        expect(params).toMatchObject({ recent_first: true, limit: 50 })
        return { items: [], next_cursor: '0:0', latest_cursor: '0:0', has_more: false } as never
      }
      throw new Error('unexpected request')
    })

    await chat.sync(false)

    expect(calls).toEqual(['api/conversation/list', 'api/conversation/sync'])
    expect((chat as any).activityCursor).toBe('0:0')
    expect(chat.error).toBe('')
  })

  it('shows the most recent activity page and keeps its highest position for later polling', async () => {
    Object.assign(chat, { syncToken: '', activityCursor: '' })
    const recent = conversation('3')
    recent.last = { srv_ts: 100 } as Conversation['last']
    const older = conversation('2')
    older.last = { srv_ts: 50 } as Conversation['last']
    const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      if (endpoint === 'api/conversation/list') {
        if ('recent_first' in (params || {}))
          return {
            items: [recent, older],
            next_cursor: '50:2',
            latest_cursor: '100:3',
            has_more: true,
          } as never
        expect(params).toMatchObject({ cursor: '100:3', limit: 500 })
        return { items: [], next_cursor: '100:3', has_more: false } as never
      }
      if (endpoint === 'api/conversation/sync')
        return { changed_ids: [], sync_token: 'baseline', has_more: false } as never
      throw new Error('unexpected request')
    })

    await chat.loadConversations()

    expect(chat.conversations.map((item) => item.conversation.conv_id)).toEqual(['3', '2'])
    expect((chat as any).activityCursor).toBe('100:3')
    expect(request.mock.calls.map(([endpoint]) => endpoint)).toEqual([
      'api/conversation/list',
      'api/conversation/sync',
    ])
  })

  it('reconciles list changes during a long lived online session', async () => {
    Object.assign(chat, {
      authenticated: true,
      syncToken: 'previous',
      activityCursor: '100:3',
      lastActivityPollAt: Date.now() - 6 * 60 * 1000,
      lastConversationSyncAt: Date.now() - 6 * 60 * 1000,
      messageSync: { resume: vi.fn(), stop: vi.fn() },
    })
    const calls: string[] = []
    vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      calls.push(endpoint)
      if (endpoint === 'api/conversation/sync') {
        expect(params).toMatchObject({ sync_token: 'previous' })
        return { changed_ids: [], sync_token: 'next', has_more: false } as never
      }
      if (endpoint === 'api/conversation/list') {
        expect(params).toMatchObject({ cursor: '100:3' })
        return { items: [], next_cursor: '100:3', has_more: false } as never
      }
      throw new Error('unexpected request')
    })

    await chat.sync(false)

    expect(calls).toEqual(['api/conversation/sync'])
    expect((chat as any).syncToken).toBe('next')
    expect(chat.lastConversationSyncAt).toBeGreaterThan(Date.now() - 1000)
    await chat.sync(false)
    expect(calls).toEqual(['api/conversation/sync'])
  })

  it('retries a failed startup sync without a second activity query', async () => {
    vi.mocked(readChatCache).mockResolvedValue({
      ...empty(),
      syncToken: 'previous',
      activityCursor: '100:3',
    })
    let syncReads = 0
    const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
      if (endpoint === 'api/user/detail') return { uid: '42' } as never
      if (endpoint === 'api/conversation/sync') {
        if (++syncReads === 1) throw new Error('temporary sync failure')
        return {
          changed_ids: [],
          sync_token: 'next',
          server_epoch: 'test',
          has_more: false,
        } as never
      }
      if (endpoint === 'api/conversation/list') throw new Error('unexpected activity query')
      return { items: [], groups: [], state_id: '1', ver: '1' } as never
    })

    await chat.start()
    expect(chat.error).toBe('temporary sync failure')
    expect(chat.lastConversationSyncAt).toBe(0)
    await chat.sync(false)

    expect(syncReads).toBe(2)
    expect(chat.error).toBe('')
    expect(
      request.mock.calls.filter(([endpoint]) => endpoint === 'api/conversation/list'),
    ).toHaveLength(0)
  })

  it('skips local writes when activity polling finds no change', async () => {
    Object.assign(chat, {
      authenticated: true,
      syncToken: 'previous',
      activityCursor: '100:3',
      messageSync: { resume: vi.fn(), stop: vi.fn() },
    })
    vi.spyOn(api, 'call').mockResolvedValue({
      items: [],
      next_cursor: '100:3',
      has_more: false,
    } as never)

    await chat.sync(false)

    expect(writeChatCachePage).not.toHaveBeenCalled()
    expect(chat.lastActivityPollAt).toBeGreaterThan(Date.now() - 1000)
  })

  it('does not repeat an empty activity page when history sync triggers more checks', async () => {
    Object.assign(chat, {
      authenticated: true,
      syncToken: 'previous',
      activityCursor: '100:3',
      lastConversationSyncAt: Date.now(),
      lastActivityPollAt: 0,
      messageSync: {
        resume: async () => {
          await api.call('api/history/sync', { conv_id: '3' })
        },
        stop: vi.fn(),
      },
    })
    const calls: string[] = []
    vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      calls.push(endpoint)
      if (endpoint === 'api/history/sync') return {} as never
      if (endpoint === 'api/conversation/list') {
        expect(params).toMatchObject({ cursor: '100:3', limit: 500 })
        return { items: null, next_cursor: '100:3', has_more: false, latest_cursor: '' } as never
      }
      throw new Error('unexpected request')
    })

    for (let check = 0; check < 4; check++) await chat.sync(false)

    expect(calls.filter((endpoint) => endpoint === 'api/history/sync')).toHaveLength(4)
    expect(calls.filter((endpoint) => endpoint === 'api/conversation/list')).toHaveLength(1)

    const beforeFiveMinutesMs = 4 * 60 * 1000
    chat.lastActivityPollAt = Date.now() - beforeFiveMinutesMs
    await chat.sync(false)
    expect(calls.filter((endpoint) => endpoint === 'api/conversation/list')).toHaveLength(1)

    chat.lastActivityPollAt = 0
    await chat.sync(false)
    expect(calls.filter((endpoint) => endpoint === 'api/conversation/list')).toHaveLength(2)
  })

  it('retries an interrupted sync baseline even when activity discovery already started', async () => {
    const calls: string[] = []
    Object.assign(chat, {
      authenticated: true,
      syncToken: '',
      activityCursor: '100:3',
      messageSync: { resume: vi.fn(), stop: vi.fn() },
    })
    vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      calls.push(endpoint)
      if (endpoint === 'api/conversation/sync')
        return { changed_ids: [], sync_token: 'baseline', full: false, has_more: false } as never
      if (endpoint === 'api/conversation/list') {
        expect(params).toMatchObject({ cursor: '100:3', limit: 500 })
        return { items: [], next_cursor: '100:3', has_more: false } as never
      }
      throw new Error('unexpected request')
    })

    await chat.sync(false)

    expect(calls).toEqual(['api/conversation/sync'])
    expect((chat as any).syncToken).toBe('baseline')
  })

  it('starts activity discovery after completing a resumed sync without an activity cursor', async () => {
    const calls: string[] = []
    Object.assign(chat, {
      authenticated: true,
      syncToken: 'previous',
      activityCursor: '',
      conversationProgress: {
        cursor: 'page-2',
        token: 'candidate',
        full: false,
        generation: 'round',
      },
      messageSync: { resume: vi.fn(), stop: vi.fn() },
    })
    vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      calls.push(endpoint)
      if (endpoint === 'api/conversation/sync')
        return { changed_ids: [], sync_token: 'candidate', full: false, has_more: false } as never
      if (endpoint === 'api/conversation/list') {
        expect(params).toMatchObject({ limit: 50 })
        return { items: [], next_cursor: '0:0', latest_cursor: '0:0', has_more: false } as never
      }
      throw new Error('unexpected request')
    })

    await chat.sync(false)

    expect(calls).toEqual(['api/conversation/sync', 'api/conversation/list'])
    expect((chat as any).activityCursor).toBe('0:0')
  })

  it('waits for background activity polling before starting a direct list sync', async () => {
    let activityRequested!: () => void
    let releaseActivity!: (page: unknown) => void
    const requested = new Promise<void>((resolve) => (activityRequested = resolve))
    const activity = new Promise<unknown>((resolve) => (releaseActivity = resolve))
    let activityReads = 0
    let syncReads = 0
    Object.assign(chat, {
      authenticated: true,
      syncToken: 'previous',
      activityCursor: '0:0',
      messageSync: { resume: vi.fn(), stop: vi.fn() },
    })
    vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
      if (endpoint === 'api/conversation/sync') {
        syncReads++
        return { changed_ids: [], sync_token: 'next', full: false, has_more: false } as never
      }
      if (endpoint !== 'api/conversation/list') throw new Error('unexpected request')
      if (++activityReads === 1) {
        activityRequested()
        return (await activity) as never
      }
      return { items: [], next_cursor: '100:3', has_more: false } as never
    })

    const polling = chat.sync(false)
    await requested
    const loading = chat.loadConversations()
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(syncReads).toBe(0)
    releaseActivity({ items: [], next_cursor: '100:3', has_more: false })
    await Promise.all([polling, loading])
    expect(syncReads).toBe(1)
    expect(activityReads).toBe(1)
  })

  it('waits for activity polling before applying a pushed conversation refresh', async () => {
    const stale = conversation('3')
    stale.last = { msg_seq: '1', srv_ts: 100 } as Conversation['last']
    const fresh = conversation('3')
    fresh.last = { msg_seq: '2', srv_ts: 200 } as Conversation['last']
    let releaseActivity!: (page: unknown) => void
    let activityRequested!: () => void
    const activity = new Promise<unknown>((resolve) => (releaseActivity = resolve))
    const requested = new Promise<void>((resolve) => (activityRequested = resolve))
    let detailReads = 0
    Object.assign(chat, {
      authenticated: true,
      syncToken: 'previous',
      activityCursor: '0:0',
      messageSync: { resume: vi.fn(), stop: vi.fn() },
    })
    vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      if (endpoint !== 'api/conversation/list' && endpoint !== 'api/conversation/details')
        throw new Error('unexpected request')
      if ('limit' in (params || {})) {
        activityRequested()
        return (await activity) as never
      }
      detailReads++
      return { items: [fresh], removed_ids: [] } as never
    })

    const polling = chat.sync(false)
    await requested
    const refreshing = chat.refreshConversations(['3'])
    await new Promise((resolve) => setTimeout(resolve, 30))
    expect(detailReads).toBe(0)
    releaseActivity({ items: [stale], next_cursor: '100:3', has_more: false })
    await Promise.all([polling, refreshing])
    expect(detailReads).toBe(1)
    expect(chat.conversations[0]?.last?.msg_seq).toBe('2')
  })

  it('persists normalized membership and read state with the activity cursor', async () => {
    const item = conversation('3')
    item.conversation.conv_type = 2
    item.conversation.member_ver = '4'
    item.settings.member_status = 0
    item.last = { msg_seq: '3' } as Conversation['last']
    item.unread_count = 5
    Object.assign(chat, {
      authenticated: true,
      syncToken: 'previous',
      activityCursor: '0:0',
      messageSync: { resume: vi.fn(), stop: vi.fn() },
      confirmedReadWatermarks: { '3': '3' },
    })
    chat.removedGroups = { '3': '5' }
    let persisted: Conversation | undefined
    let savedCursor: string | undefined
    vi.mocked(writeChatCachePage).mockImplementation(async (_uid, page) => {
      persisted = structuredClone(page.items[0] as Conversation)
      savedCursor = page.metadata?.activityCursor
    })
    vi.spyOn(api, 'call').mockResolvedValue({
      items: [item],
      next_cursor: '100:3',
      has_more: false,
    } as never)

    await chat.sync(false)

    expect(savedCursor).toBe('100:3')
    expect(persisted?.settings.member_status).toBe(2)
    expect(persisted?.conversation.member_ver).toBe('5')
    expect(persisted?.unread_count).toBe(0)
  })

  it('finishes message synchronization when activity polling fails', async () => {
    const resume = vi.fn().mockResolvedValue(undefined)
    Object.assign(chat, {
      authenticated: true,
      syncToken: 'previous',
      activityCursor: '0:0',
      messageSync: { resume, stop: vi.fn() },
    })
    vi.spyOn(api, 'call').mockRejectedValue(new Error('activity unavailable'))
    await chat.sync(false)
    expect(resume).toHaveBeenCalledOnce()
    expect(chat.error).toBe('activity unavailable')
  })

  it('resumes the activity cursor and commits each new position with its rows', async () => {
    vi.mocked(readChatCache).mockResolvedValue({
      ...empty(),
      conversations: [conversation('1')],
      syncToken: 'previous',
      activityCursor: '100:2',
    })
    const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      if (endpoint === 'api/user/detail') return { uid: '42' } as never
      if (endpoint === 'api/conversation/sync')
        return { changed_ids: [], sync_token: 'next', full: false, has_more: false } as never
      if (endpoint === 'api/conversation/list') {
        expect(params).toMatchObject({ cursor: '100:2', limit: 500 })
        return {
          items: [conversation('3')],
          next_cursor: '200:3',
          has_more: false,
        } as never
      }
      return { items: [], groups: [], has_more: false } as never
    })
    await chat.start()
    expect(chat.error).toBe('')
    expect(
      request.mock.calls.filter(([endpoint]) => endpoint === 'api/conversation/list'),
    ).toHaveLength(0)
    await chat.sync(false)
    expect(chat.conversations.map((item) => item.conversation.conv_id)).toEqual(['3', '1'])
    expect(writeChatCachePage).toHaveBeenCalledWith(
      '42',
      expect.objectContaining({
        items: [
          expect.objectContaining({ conversation: expect.objectContaining({ conv_id: '3' }) }),
        ],
        metadata: { activityCursor: '200:3' },
      }),
    )
    expect(
      request.mock.calls.filter(([endpoint]) => endpoint === 'api/conversation/list'),
    ).toHaveLength(1)
  })

  it('decorates private conversations from the friend cache without detail fanout', async () => {
    vi.mocked(readChatCache).mockResolvedValue({
      ...empty(),
      friends: [{ ...friend('1'), avatar_small: 'https://example.com/a.png' }],
      friendCursor: { stateId: '11', ver: '10' },
      conversations: [conversation('1')],
      syncToken: 'previous',
    })
    const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      if (endpoint === 'api/user/detail') return { uid: '42' } as never
      if (endpoint === 'api/friend/list') {
        expect(params).toMatchObject({ state_id: '11', after_ver: '10', limit: 50 })
        return {
          items: [],
          state_id: '11',
          ver: '10',
        } as never
      }
      if (endpoint === 'api/group/list') return { items: [], groups: [] } as never
      if (endpoint === 'api/conversation/list')
        return { items: [], next_cursor: '0:0', latest_cursor: '0:0', has_more: false } as never
      expect(params).toMatchObject({ sync_token: 'previous' })
      return { full: false, items: [], sync_token: 'next' } as never
    })
    await chat.start()
    expect(chat.error).toBe('')
    expect(chat.conversations[0]).toMatchObject({
      title: '昵称1',
      avatar: 'https://example.com/a.png',
    })
    chat.friends[0]!.remark = '本人的备注'
    chat.decorate()
    expect(chat.conversations[0]!.title).toBe('本人的备注')
    chat.conversations[0]!.settings.remark = '旧会话投影备注'
    chat.friends[0]!.remark = ''
    chat.decorate()
    expect(chat.conversations[0]!.title).toBe('昵称1')
    expect(request.mock.calls.filter(([path]) => path === 'api/user/detail')).toHaveLength(1)
  })

  it('loads conversation pages independently of contact pagination and commits each batch', async () => {
    const pages = { friend: 0, group: 0, conversation: 0 }
    vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      if (endpoint === 'api/user/detail') return { uid: '42' } as never
      if (endpoint === 'api/conversation/sync') {
        const index = pages.conversation++
        expect(params).toMatchObject({ limit: index ? 500 : 50, cursor: index ? 'next-page' : '' })
        return {
          changed_ids: [String(index + 1)],
          full: true,
          sync_token: 'baseline',
          has_more: index === 0,
          next_cursor: index ? '' : 'next-page',
        } as never
      }
      if (endpoint === 'api/conversation/list')
        return { items: [], next_cursor: '0:0', latest_cursor: '0:0', has_more: false } as never
      if (endpoint === 'api/conversation/details') {
        return { items: (params as { conv_ids: string[] }).conv_ids.map(conversation) } as never
      }
      if (endpoint === 'api/friend/request_list' || endpoint === 'api/group/request_list')
        return { items: [] } as never
      const kind = endpoint.split('/')[1] as 'friend' | 'group'
      const index = pages[kind]++
      expect(params).toMatchObject({ limit: index ? 500 : 50 })
      return {
        items: kind === 'friend' ? [friend(String(index + 1))] : [],
        groups: kind === 'group' ? [group(String(index + 1))] : undefined,
        state_id: '1',
        ver: '3',
        next_ver: String(index + 1),
        next_id: String(index + 1),
        has_more: index < 2,
      } as never
    })
    await chat.start()
    expect(chat.error).toBe('')
    expect(chat.friends).toHaveLength(3)
    expect(chat.groups).toHaveLength(3)
    expect(chat.conversations).toHaveLength(2)
    const writes = vi
      .mocked(writeChatCachePage)
      .mock.calls.filter(([, page]) => page.kind === 'conversations')
    const syncWrites = writes.filter(([, page]) => page.metadata?.syncToken !== undefined)
    expect(syncWrites).toHaveLength(2)
    expect(syncWrites[0]![1].metadata).toMatchObject({
      syncToken: '',
      conversationProgress: { cursor: 'next-page' },
    })
    expect(syncWrites[1]![1].metadata).toMatchObject({
      syncToken: 'baseline',
      conversationProgress: null,
    })
  })
  it('restores per-account data and merges updates and deletions using saved cursors', async () => {
    vi.mocked(readChatCache).mockResolvedValue({
      ...empty(),
      friends: [friend('1'), friend('2')],
      groups: [group('3'), group('4')],
      friendCursor: { stateId: '11', ver: '10' },
      groupCursor: { stateId: '12', ver: '20' },
      conversations: [conversation('5'), conversation('6')],
      syncToken: 'previous',
    })
    vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      if (endpoint === 'api/user/detail') return { uid: '42' } as never
      if (endpoint === 'api/conversation/sync') {
        expect(params).toMatchObject({ sync_token: 'previous' })
        return {
          full: false,
          changed_ids: ['7'],
          removed_ids: ['5'],
          sync_token: 'next',
        } as never
      }
      if (endpoint === 'api/conversation/list')
        return { items: [], next_cursor: '0:0', latest_cursor: '0:0', has_more: false } as never
      if (endpoint === 'api/conversation/details') {
        expect(params).toEqual({ conv_ids: ['7'] })
        return { items: [{ ...conversation('7'), unread_count: 9 }] } as never
      }
      const isFriend = endpoint === 'api/friend/list'
      expect(params).toMatchObject({
        full: false,
        state_id: isFriend ? '11' : '12',
        after_ver: isFriend ? '10' : '20',
        after_id: '18446744073709551615',
      })
      return {
        state_id: isFriend ? '11' : '12',
        ver: isFriend ? '11' : '21',
        items: isFriend ? [friend('1', 1), friend('8')] : [{ conv_id: '3', removed_ts: 1 }],
        groups: isFriend ? undefined : [group('9')],
        has_more: false,
      } as never
    })
    await chat.start()
    expect(chat.error).toBe('')
    expect(chat.friends.map((item) => item.friend_uid)).toEqual(['2', '8'])
    expect(chat.groups.map((item) => item.conv_id)).toEqual(['4', '9'])
    expect(chat.conversations.map((item) => item.conversation.conv_id)).toEqual(['7', '6'])
    expect(chat.unread).toBe('9')
    expect(readChatCache).toHaveBeenCalledWith('42', 'window')
  })
  it('restarts an invalid social cursor with a first page of 50 and replaces stale rows', async () => {
    vi.mocked(readChatCache).mockResolvedValue({
      ...empty(),
      friends: [friend('old')],
      friendCursor: { stateId: 'old', ver: '8' },
    })
    let attempt = 0
    vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      if (endpoint === 'api/user/detail') return { uid: '42' } as never
      if (endpoint === 'api/friend/list') {
        if (!attempt++) throw new ApiError(3410, 'reset')
        expect(params).toMatchObject({ full: true, state_id: '0', limit: 50 })
        return { items: [friend('9')], state_id: 'new', ver: '9', has_more: false } as never
      }
      return {
        items: [],
        groups: [],
        has_more: false,
        full: true,
        next_cursor: '0:0',
        latest_cursor: '0:0',
      } as never
    })
    await chat.start()
    expect(chat.error).toBe('')
    expect(chat.friends.map((item) => item.friend_uid)).toEqual(['9'])
  })
  it('persists completed batches, displays them immediately and resumes after a network failure', async () => {
    let fail = true
    const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      if (endpoint === 'api/conversation/sync') {
        const cursor = (params as { cursor: string }).cursor
        if (cursor === 'page-1' && fail) throw new Error('network unavailable')
        return {
          changed_ids: [cursor ? '2' : '1'],
          full: true,
          sync_token: 'candidate',
          has_more: !cursor,
          next_cursor: cursor ? '' : 'page-1',
        } as never
      }
      if (endpoint === 'api/conversation/list')
        return { items: [], next_cursor: '0:0', latest_cursor: '0:0', has_more: false } as never
      if (endpoint === 'api/conversation/details') {
        return { items: (params as { conv_ids: string[] }).conv_ids.map(conversation) } as never
      }
      throw new Error('unexpected request')
    })
    await expect(chat.loadConversations()).rejects.toThrow('network unavailable')
    expect(chat.conversations.map((item) => item.conversation.conv_id)).toEqual(['1'])
    expect(writeChatCachePage).toHaveBeenLastCalledWith(
      '42',
      expect.objectContaining({
        metadata: expect.objectContaining({
          syncToken: '',
          conversationProgress: expect.objectContaining({ cursor: 'page-1' }),
        }),
      }),
    )
    fail = false
    request.mockClear()
    await chat.loadConversations()
    expect(request.mock.calls[0]![1]).toMatchObject({ cursor: 'page-1', limit: 500 })
    expect(chat.conversations.map((item) => item.conversation.conv_id)).toEqual(['2', '1'])
    expect(writeChatCachePage).toHaveBeenCalledWith(
      '42',
      expect.objectContaining({
        metadata: expect.objectContaining({ syncToken: 'candidate', conversationProgress: null }),
      }),
    )
    request.mockClear()
    chat.authenticated = true
    await chat.sync(false)
    expect(request).not.toHaveBeenCalled()
    chat.lastActivityPollAt = 0
    await chat.sync(false)
    expect(request.mock.calls.map(([endpoint]) => endpoint)).toEqual(['api/conversation/list'])
  })
})

describe('list cache clearing', () => {
  it('resets all list baselines and reloads full lists while preserving login and drafts', async () => {
    vi.mocked(readChatCache).mockResolvedValue({
      ...empty(),
      friends: [friend('1')],
      groups: [group('2')],
      conversations: [conversation('3')],
      friendCursor: { stateId: '11', ver: '10' },
      groupCursor: { stateId: '12', ver: '20' },
      syncToken: 'old',
      unread: '4',
    })
    const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
      if (endpoint === 'api/user/detail') return { uid: '42', nickname: '我' } as never
      return {
        items: [],
        groups: [],
        has_more: false,
        full: false,
        next_cursor: '0:0',
        latest_cursor: '0:0',
      } as never
    })
    await chat.start()
    chat.drafts['3'] = '未发出的草稿'
    const selected = conversation('3')
    chat.selected = selected
    await chat.clearListCache()
    expect(deleteChatCache).toHaveBeenCalledExactlyOnceWith('42', 'window')
    expect([chat.friends, chat.groups, chat.conversations]).toEqual([[], [], []])
    expect(chat.unread).toBe('0')
    expect(chat.authenticated).toBe(true)
    expect(chat.profile?.nickname).toBe('我')
    expect(chat.drafts['3']).toBe('未发出的草稿')
    expect(chat.selected?.conversation.conv_id).toBe('3')
    request.mockClear()
    await chat.loadSocial()
    await chat.loadConversations()
    expect(request.mock.calls.map(([endpoint]) => endpoint)).toEqual([
      'api/friend/list',
      'api/group/list',
      'api/conversation/list',
      'api/conversation/sync',
    ])
    for (const [, params] of request.mock.calls.slice(0, 2))
      expect(params).toMatchObject({ full: true, state_id: '0', after_ver: '0', limit: 50 })
    expect(request.mock.calls[3]![1]).toMatchObject({ sync_token: '' })
  })
  it('waits for in-flight writes and joins new sync requests so old data cannot refill the cache', async () => {
    let finish!: (value: unknown) => void
    const response = new Promise((resolve) => {
      finish = resolve
    })
    const events: string[] = []
    vi.mocked(writeChatCachePage).mockImplementation(async () => {
      events.push('write')
    })
    vi.mocked(deleteChatCache).mockImplementation(async () => {
      events.push('delete')
    })
    vi.spyOn(api, 'call').mockImplementation(async (endpoint) =>
      endpoint === 'api/friend/list'
        ? ((await response) as never)
        : ({ items: [], groups: [] } as never),
    )
    const syncing = chat.loadSocial()
    const clearing = chat.clearListCache()
    expect(chat.clearListCache()).toBe(clearing)
    expect(chat.loadSocial()).toBe(clearing)
    expect(chat.loadConversations()).toBe(clearing)
    expect(deleteChatCache).not.toHaveBeenCalled()
    finish({ items: [friend('8')], state_id: '1', ver: '1' })
    await syncing
    await clearing
    expect(events).toEqual(['write', 'write', 'delete'])
    expect(chat.friends).toEqual([])
    expect(chat.conversations).toEqual([])
  })
  it('waits for an in-flight activity page before deleting the list cache', async () => {
    let activityRequested!: () => void
    let releaseActivity!: (page: unknown) => void
    const requested = new Promise<void>((resolve) => (activityRequested = resolve))
    const activity = new Promise<unknown>((resolve) => (releaseActivity = resolve))
    const events: string[] = []
    Object.assign(chat, {
      authenticated: true,
      syncToken: 'previous',
      activityCursor: '0:0',
      messageSync: { resume: vi.fn(), stop: vi.fn() },
    })
    vi.spyOn(api, 'call').mockImplementation(async () => {
      activityRequested()
      return (await activity) as never
    })
    vi.mocked(writeChatCachePage).mockImplementation(async () => {
      events.push('activity write')
    })
    vi.mocked(deleteChatCache).mockImplementation(async () => {
      events.push('cache delete')
    })

    const polling = chat.sync(false)
    await requested
    const clearing = chat.clearListCache()
    await Promise.resolve()
    expect(deleteChatCache).not.toHaveBeenCalled()
    releaseActivity({ items: [conversation('3')], next_cursor: '100:3', has_more: false })
    await Promise.all([polling, clearing])
    expect(events).toEqual(['activity write', 'cache delete'])
    expect((chat as any).activityCursor).toBe('')
    expect(chat.conversations).toEqual([])
  })
  it('retains state when storage deletion fails and permits retry', async () => {
    chat.friends = [friend('1')]
    vi.mocked(deleteChatCache).mockRejectedValueOnce(new Error('storage blocked'))
    await expect(chat.clearListCache()).rejects.toThrow('storage blocked')
    expect(chat.friends).toHaveLength(1)
    await chat.clearListCache()
    expect(chat.friends).toEqual([])
    expect(deleteChatCache).toHaveBeenCalledTimes(2)
  })
})

describe('known conversation changes', () => {
  it('coalesces duplicate push IDs and loads details without rediscovery', async () => {
    chat.conversations = [conversation('1')]
    const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      expect(endpoint).toBe('api/conversation/details')
      expect(params).toEqual({ conv_ids: ['1', '2'] })
      return { items: [{ ...conversation('1'), unread_count: 3 }, conversation('2')] } as never
    })
    await Promise.all([chat.refreshConversations(['1']), chat.refreshConversations(['1', '2'])])
    expect(request).toHaveBeenCalledTimes(1)
    expect(chat.conversations).toHaveLength(2)
    expect(chat.unread).toBe('3')
  })
})

it('does not resurrect unread counts when a confirmed read arrives during a detail request', async () => {
  const initial = {
    ...conversation('1'),
    unread_count: 3,
    last: { conv_id: '1', msg_seq: '7', srv_ts: 100 },
  } as Conversation
  chat.conversations = [initial]
  chat.unread = '3'
  let release!: (value: unknown) => void
  let loading!: () => void
  const started = new Promise<void>((resolve) => {
    loading = resolve
  })
  const details = new Promise((resolve) => {
    release = resolve
  })
  vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
    if (endpoint === 'api/conversation/sync')
      return { changed_ids: ['1'], sync_token: 'next', full: false, has_more: false } as never
    if (endpoint === 'api/conversation/list' && 'limit' in (params || {}))
      return { items: [], next_cursor: '0:0', latest_cursor: '0:0', has_more: false } as never
    loading()
    return (await details) as never
  })
  const task = chat.loadConversations()
  await started
  chat.receive({
    conv_id: '1',
    msg_seq: '8',
    change_seq: '8',
    msg_type: 11,
    body: JSON.stringify({ operation: 1, read_seq: '7' }),
  } as never)
  release({ items: [{ ...initial, unread_count: 3 }] })
  await task
  expect(chat.conversations[0]?.unread_count).toBe(0)
  const saved = vi
    .mocked(writeChatCachePage)
    .mock.calls.map(([, page]) => page)
    .find((page) => page.items.length > 0)!
  expect((saved.items[0] as Conversation).unread_count).toBe(0)
})

it('retains a transient selected conversation when an unrelated page is refreshed', async () => {
  chat.conversations = [conversation('1')]
  chat.selected = conversation('99')
  vi.spyOn(api, 'call').mockResolvedValue({ items: [conversation('1')] } as never)
  await chat.refreshConversations(['1'])
  expect(chat.selected?.conversation.conv_id).toBe('99')
})
it('closes the selected conversation only when the refreshed page explicitly removes it', async () => {
  chat.conversations = [conversation('1')]
  chat.selected = conversation('99')
  vi.spyOn(api, 'call').mockResolvedValue({ items: [], removed_ids: ['99'] } as never)
  await chat.refreshConversations(['99'])
  expect(chat.selected).toBeNull()
})
it('queues startup refreshes until cached rows and their baseline have been restored', async () => {
  let restore!: (value: ChatCache) => void
  vi.mocked(readChatCache).mockReturnValue(
    new Promise((resolve) => {
      restore = resolve
    }),
  )
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/user/detail') return { uid: '42' } as never
    if (endpoint === 'api/conversation/list')
      return { items: [], next_cursor: '0:0', latest_cursor: '0:0', has_more: false } as never
    if (endpoint === 'api/conversation/details')
      return { items: [{ ...conversation('1'), unread_count: 5 }] } as never
    if (endpoint === 'api/conversation/sync')
      return { changed_ids: [], sync_token: 'previous', full: false, has_more: false } as never
    return { items: [], groups: [], state_id: '1', ver: '1' } as never
  })
  const starting = chat.start()
  const refresh = chat.refreshConversations(['1'])
  // claimChatCache yields once before the read starts.
  await Promise.resolve()
  expect(request).not.toHaveBeenCalled()
  restore({
    ...empty(),
    conversations: [{ ...conversation('1'), unread_count: 1 }],
    syncToken: 'previous',
    unread: '1',
  })
  await Promise.all([starting, refresh])
  expect(chat.error).toBe('')
  expect(chat.conversations[0]?.unread_count).toBe(5)
})

it('replays a push received during cache restoration after restoring the old snapshot', async () => {
  let restore!: (value: ChatCache) => void
  vi.mocked(readChatCache).mockReturnValue(
    new Promise((resolve) => {
      restore = resolve
    }),
  )
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/user/detail') return { uid: '42' } as never
    if (endpoint === 'api/conversation/list')
      return { items: [], next_cursor: '0:0', latest_cursor: '0:0', has_more: false } as never
    if (endpoint === 'api/conversation/details')
      return { items: [{ ...conversation('1'), unread_count: 5 }] } as never
    if (endpoint === 'api/conversation/sync')
      return { changed_ids: [], sync_token: 'previous', full: false, has_more: false } as never
    return { items: [], groups: [], state_id: '1', ver: '1' } as never
  })
  const starting = chat.start()
  chat.receive({ conv_id: '1', msg_seq: '8', change_seq: '8', msg_type: 1, body: '{}' } as never)
  await Promise.resolve()
  expect(request).not.toHaveBeenCalled()
  restore({
    ...empty(),
    conversations: [{ ...conversation('1'), unread_count: 1 }],
    syncToken: 'previous',
    unread: '1',
  })
  await starting
  // loadConversations joins the queued refresh before discovering an empty delta.
  expect(chat.conversations[0]?.unread_count).toBe(5)
})

it('does not resume an old account refresh after its cache clear finishes', async () => {
  let finish!: () => void
  vi.mocked(deleteChatCache).mockImplementationOnce(
    () => new Promise((resolve) => (finish = resolve)),
  )
  const clearing = chat.clearListCache()
  await vi.waitFor(() => expect(finish).toBeTypeOf('function'))
  const queued = chat.refreshConversations(['90'])
  chat.reset()
  const request = vi.spyOn(api, 'call')
  finish()
  await Promise.all([clearing, queued])
  expect(request).not.toHaveBeenCalled()
})

it('does not start a new account sync after waiting for an old refresh', async () => {
  let finish!: (value: never) => void
  const request = vi
    .spyOn(api, 'call')
    .mockImplementationOnce(() => new Promise((resolve) => (finish = resolve)))
  const refresh = chat.refreshConversations(['90'])
  const queued = chat.loadConversations()
  await vi.waitFor(() => expect(finish).toBeTypeOf('function'))
  chat.reset()
  finish({ items: [] } as never)
  await Promise.all([refresh, queued])
  expect(request).toHaveBeenCalledTimes(1)
})

it('ignores a late cursor rejection after an account reset without writing a new checkpoint', async () => {
  chat.conversations = [conversation('90')]
  ;(chat as any).syncToken = 'previous'
  let fail!: (error: Error) => void
  vi.spyOn(api, 'call').mockImplementationOnce(
    () => new Promise((_resolve, reject) => (fail = reject)),
  )
  const syncing = chat.loadConversations()
  chat.reset()
  fail(new ApiError(3409, 'old cursor expired'))
  await syncing
  expect(writeChatCachePage).not.toHaveBeenCalled()
})

it.each([1, 11])(
  'does not publish an old push refresh error after resetting (type %s)',
  async (type) => {
    let fail!: (error: Error) => void
    vi.spyOn(chat, 'refreshConversations').mockImplementationOnce(
      () => new Promise((_resolve, reject) => (fail = reject)),
    )
    chat.receive({
      conv_id: '90',
      msg_seq: '1',
      change_seq: '1',
      msg_type: type,
      body: '{}',
    } as never)
    chat.reset()
    fail(new Error('old account request failed'))
    await Promise.resolve()
    expect(chat.error).toBe('')
  },
)

it('releases history loading when a refresh removes the selected conversation', async () => {
  vi.spyOn(chat, 'loadHistory').mockImplementationOnce(
    () =>
      new Promise<void>((resolve) => {
        finish = resolve as never
      }),
  )
  let finish!: (value: never) => void
  vi.spyOn(api, 'call').mockResolvedValue({ items: [], removed_ids: ['90'] } as never)
  const selecting = chat.select(conversation('90'))
  await chat.refreshConversations(['90'])
  expect(chat.selected).toBeNull()
  expect(chat.history.loading).toBe(false)
  expect(chat.history.more).toBe(false)
  expect(chat.history.cursor).toBe('0')
  finish({ items: [], has_more: false, next_seq: '0' } as never)
  await selecting
  expect(chat.history.loading).toBe(false)
})

it('keeps pinned conversations first and orders each group by visible message time descending', () => {
  const older = conversation('100')
  older.last = { srv_ts: 100 } as Conversation['last']
  const newer = conversation('200')
  newer.last = { srv_ts: 200 } as Conversation['last']
  const pinned = conversation('300')
  pinned.last = { srv_ts: 300 } as Conversation['last']
  pinned.settings.pinned_order = 1
  chat.conversations = [newer, older, pinned]
  chat.decorate()
  expect(chat.conversations.map((item) => item.conversation.conv_id)).toEqual(['300', '200', '100'])
})

it('keeps a detail refresh queued until its cache write succeeds', async () => {
  const previous = conversation('9')
  previous.unread_count = 1
  const updated = conversation('9')
  updated.unread_count = 5
  chat.conversations = [previous]
  chat.unread = '1'
  chat.decorate()
  const request = vi.spyOn(api, 'call').mockResolvedValue({ items: [updated] } as never)
  vi.mocked(writeChatCachePage).mockRejectedValueOnce(new Error('storage blocked'))

  await expect(chat.refreshConversations(['9'])).rejects.toThrow('storage blocked')
  expect(chat.conversations[0]?.unread_count).toBe(1)
  expect(chat.unread).toBe('1')

  await chat.refreshConversations(['9'])
  expect(request).toHaveBeenCalledTimes(2)
  expect(chat.conversations[0]?.unread_count).toBe(5)
  expect(chat.unread).toBe('5')
})

it('moves pinned conversations and excludes muted messages only from the navigation badge', async () => {
  const first = conversation('99')
  first.unread_count = 2
  const other = conversation('90')
  other.unread_count = 3
  chat.conversations = [first, other]
  chat.unread = '5'
  chat.decorate()
  expect(chat.notificationUnread).toBe(5)
  const updated = {
    ...other,
    settings: { ...other.settings, pinned_order: 1, mute_until_ts: '18446744073709551615' },
  }
  const request = vi.spyOn(api, 'call').mockResolvedValueOnce({ items: [updated] } as never)
  await chat.refreshConversations(['90'])
  expect(chat.conversations[0]?.conversation.conv_id).toBe('90')
  expect(chat.notificationUnread).toBe(2)
  expect(chat.unread).toBe('5')
  expect(chat.conversations[0]?.unread_count).toBe(3)
  expect(writeChatCachePage).toHaveBeenCalledWith(
    '42',
    expect.objectContaining({ items: [updated] }),
  )
  request.mockResolvedValueOnce({ items: [other] } as never)
  await chat.refreshConversations(['90'])
  expect(chat.conversations[0]?.conversation.conv_id).toBe('99')
  expect(chat.notificationUnread).toBe(5)
  request.mockResolvedValueOnce({ items: [], removed_ids: ['90'] } as never)
  await chat.refreshConversations(['90'])
  expect(chat.notificationUnread).toBe(2)
})

it('restores muted rows from cache and leaves other badges alone on read receipts', async () => {
  const muted = conversation('1')
  muted.settings.mute_until_ts = Number.MAX_SAFE_INTEGER
  muted.settings.pinned_order = 1
  muted.unread_count = 3
  muted.last = { msg_seq: '7' } as Conversation['last']
  const normal = conversation('2')
  normal.unread_count = 4
  normal.last = { msg_seq: '7' } as Conversation['last']
  vi.mocked(readChatCache).mockResolvedValue({
    ...empty(),
    conversations: [normal, muted],
    unread: '7',
    syncToken: 'previous',
  })
  vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/user/detail') return { uid: '42' } as never
    return {
      items: [],
      full: false,
      sync_token: 'next',
      next_cursor: '0:0',
      latest_cursor: '0:0',
    } as never
  })
  await chat.start()
  expect(chat.error).toBe('')
  expect(chat.conversations[0]?.conversation.conv_id).toBe('1')
  expect(chat.notificationUnread).toBe(4)
  const read = (conv_id: string) =>
    chat.receive({
      conv_id,
      msg_seq: '8',
      change_seq: '8',
      msg_type: 11,
      body: JSON.stringify({ operation: 1, read_seq: '7' }),
    } as never)
  read('1')
  expect(chat.unread).toBe('4')
  expect(chat.notificationUnread).toBe(4)
  read('2')
  expect(chat.unread).toBe('0')
  expect(chat.notificationUnread).toBe(0)
})

describe('timed conversation mute', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    const muted = conversation('1')
    muted.settings.mute_until_ts = Date.now() + 1000
    muted.unread_count = 3
    const normal = conversation('2')
    normal.unread_count = 5
    chat.conversations = [muted, normal]
    chat.unread = '8'
    chat.decorate()
    expect(chat.notificationUnread).toBe(5)
  })
  afterEach(() => {
    chat.reset()
    vi.useRealTimers()
  })

  it('restores alerts at expiry without waiting for another message', () => {
    const item = chat.conversations.find((row) => row.conversation.conv_id === '1')!
    expect(chat.isMuted(item)).toBe(true)
    vi.advanceTimersByTime(1000)
    expect(chat.isMuted(item)).toBe(false)
    expect(chat.notificationUnread).toBe(8)
    expect(chat.unread).toBe('8')
  })

  it('does not subtract another row when removal beats a delayed expiry callback', async () => {
    vi.setSystemTime(Date.now() + 2000)
    vi.spyOn(api, 'call').mockResolvedValue({ items: [], removed_ids: ['1'] } as never)
    const request = chat.refreshConversations(['1'])
    await vi.advanceTimersByTimeAsync(30)
    await request
    expect(chat.notificationUnread).toBe(5)
    await vi.advanceTimersByTimeAsync(2000)
    expect(chat.notificationUnread).toBe(5)
    expect(chat.unread).toBe('5')
  })

  it('cancels the previous deadline when a mute becomes permanent', async () => {
    const item = conversation('1')
    item.unread_count = 7
    item.settings.mute_until_ts = '18446744073709551615'
    vi.spyOn(api, 'call').mockResolvedValue({ items: [item] } as never)
    const request = chat.refreshConversations(['1'])
    await vi.advanceTimersByTimeAsync(30)
    await request
    expect(vi.getTimerCount()).toBe(0)
    expect(chat.notificationUnread).toBe(5)
    expect(chat.unread).toBe('12')
  })

  it('cancels expiry on sign-out', () => {
    chat.reset()
    expect(vi.getTimerCount()).toBe(0)
    vi.advanceTimersByTime(1000)
    expect(chat.notificationUnread).toBe(0)
  })
})

it('removes blocked contacts from memory and persisted cache, then restores them on unblock', async () => {
  chat.friends = [friend('20'), friend('30')]
  Object.assign(chat, { friendCursor: { stateId: '11', ver: '2' } })
  let blocked = true
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/friend/list') {
      return {
        state_id: '11',
        ver: blocked ? '3' : '4',
        has_more: false,
        items: [{ ...friend('20'), blocked, ver: blocked ? '3' : '4' }],
      } as never
    }
    return { state_id: '12', ver: '0', items: [], groups: [], has_more: false } as never
  })
  await chat.loadSocial()
  expect(chat.friends.map((item) => item.friend_uid)).toEqual(['30'])
  expect(writeChatCachePage).toHaveBeenCalledWith(
    '42',
    expect.objectContaining({
      kind: 'friends',
      items: [],
      removed: ['20'],
      metadata: { friendCursor: { stateId: '11', ver: '3' } },
    }),
  )
  blocked = false
  vi.mocked(writeChatCachePage).mockClear()
  await chat.loadSocial()
  expect(chat.friends.map((item) => item.friend_uid)).toEqual(['30', '20'])
  expect(
    request.mock.calls.filter(([endpoint]) => endpoint === 'api/friend/list')[1]?.[1],
  ).toMatchObject({
    full: false,
    state_id: '11',
    after_ver: '3',
  })
  expect(writeChatCachePage).toHaveBeenCalledWith(
    '42',
    expect.objectContaining({
      kind: 'friends',
      items: [expect.objectContaining({ friend_uid: '20', blocked: false })],
      removed: [],
    }),
  )
})

it('refreshes contacts again when a block completes during an older list request', async () => {
  chat.friends = [friend('20')]
  Object.assign(chat, { friendCursor: { stateId: '11', ver: '1' } })
  let finishOld!: (value: never) => void
  let requested!: () => void
  const firstRequested = new Promise<void>((resolve) => {
    requested = resolve
  })
  let friendReads = 0
  let blocked = false
  vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/friend/block') {
      blocked = true
      return {} as never
    }
    if (endpoint === 'api/friend/list') {
      friendReads++
      if (friendReads === 1)
        return new Promise((resolve) => {
          finishOld = resolve
          requested()
        }) as never
      expect(blocked).toBe(true)
      return {
        state_id: '11',
        ver: '2',
        items: [{ ...friend('20'), blocked: true, ver: '2' }],
        has_more: false,
      } as never
    }
    return { state_id: '12', ver: '0', items: [], groups: [], has_more: false } as never
  })
  const refreshing = chat.loadSocial()
  await firstRequested
  await api.call('api/friend/block', { target_uid: '20' })
  const afterBlock = chat.loadSocial()
  expect(afterBlock).toBe(refreshing)
  expect(chat.loadSocial()).toBe(refreshing)
  finishOld({ state_id: '11', ver: '1', items: [], has_more: false } as never)
  await Promise.all([refreshing, afterBlock])
  expect(chat.friends).toEqual([])
  expect(friendReads).toBe(2)
  expect(writeChatCachePage).toHaveBeenCalledWith(
    '42',
    expect.objectContaining({ kind: 'friends', removed: ['20'] }),
  )
})
