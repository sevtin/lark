// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { IDBFactory, IDBKeyRange } from 'fake-indexeddb'
import type { Conversation } from '../src/models/chat'

beforeEach(() => {
  vi.resetModules()
  vi.stubGlobal('indexedDB', new IDBFactory())
  vi.stubGlobal('IDBKeyRange', IDBKeyRange)
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})
const row = (id: string, unread_count = 0) =>
  ({
    conversation: { conv_id: id, conv_type: 1 },
    settings: {},
    last: { conv_id: id, msg_seq: '7', srv_ts: 100 },
    unread_count,
  }) as Conversation

it.each(['receipt-first', 'page-first'] as const)(
  'keeps IndexedDB and the UI consistent when a new row receives a read during commit (%s)',
  async (order) => {
    const cache = await import('../src/models/chat-cache')
    const { api } = await import('../src/api/client')
    const { chat } = await import('../src/stores/chat')
    vi.spyOn(chat as any, 'installMessageServices').mockResolvedValue(undefined)
    vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
    await cache.writeChatCachePage('42', {
      kind: 'conversations',
      items: [row('9')],
      metadata: { syncToken: 'previous' },
    })
    let writing!: () => void
    let finish!: () => void
    const started = new Promise<void>((resolve) => {
      writing = resolve
    })
    const gate = new Promise<void>((resolve) => {
      finish = resolve
    })
    const write = cache.writeChatCachePage
    vi.spyOn(cache, 'writeChatCachePage').mockImplementation(async (uid, page) => {
      if (page.kind !== 'conversations' || page.metadata?.syncToken !== 'candidate')
        return write(uid, page)
      if (order === 'page-first') await write(uid, page)
      writing()
      await gate
      if (order === 'receipt-first') await write(uid, page)
    })
    const receipt = vi.spyOn(cache, 'markChatCacheRead')
    vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      if (endpoint === 'api/user/detail') return { uid: '42' } as never
      if (endpoint === 'api/conversation/sync')
        return {
          changed_ids: ['1'],
          sync_token: 'candidate',
          full: false,
          has_more: false,
        } as never
      if (endpoint === 'api/conversation/list' && 'limit' in (params || {}))
        return { items: [], next_cursor: '0:0', latest_cursor: '0:0', has_more: false } as never
      if (endpoint === 'api/conversation/details') return { items: [row('1', 3)] } as never
      return { items: [], groups: [], state_id: '1', ver: '1' } as never
    })
    const starting = chat.start()
    await started
    expect(chat.conversations.some((item) => item.conversation.conv_id === '1')).toBe(false)
    chat.receive({
      conv_id: '1',
      msg_seq: '8',
      change_seq: '8',
      msg_type: 11,
      body: JSON.stringify({ operation: 1, read_seq: '7' }),
    } as never)
    expect(receipt).toHaveBeenCalledTimes(1)
    await receipt.mock.results[0]!.value
    finish()
    await starting
    expect(chat.error).toBe('')
    const saved = await cache.readChatCache('42')
    expect(saved?.syncToken).toBe('candidate')
    expect(
      saved?.conversations.find((item) => item.conversation.conv_id === '1')?.unread_count,
    ).toBe(0)
    expect(chat.conversations.find((item) => item.conversation.conv_id === '1')?.unread_count).toBe(
      0,
    )
    expect(saved?.unread).toBe(chat.unread)
    chat.reset()
  },
)

it.each(['refresh', 'sync'] as const)(
  'rechecks a newer preview after a receipt covers the local preview during %s',
  async (mode) => {
    const cache = await import('../src/models/chat-cache')
    const { api } = await import('../src/api/client')
    const { chat } = await import('../src/stores/chat')
    vi.spyOn(chat as any, 'installMessageServices').mockResolvedValue(undefined)
    vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
    const initial = row('1', 1)
    const other = row('2', 4)
    await cache.writeChatCachePage('42', {
      kind: 'conversations',
      items: [initial, other],
      metadata: { syncToken: 'previous' },
    })
    chat.conversations = [initial, other]
    ;(chat as any).syncToken = 'previous'
    ;(chat as any).activityCursor = '0:0'
    chat.unread = '5'
    let release!: (value: never) => void
    const delayed = new Promise<never>((resolve) => {
      release = resolve
    })
    const newer = (count: number) => {
      const item = row('1', count)
      item.last!.msg_seq = '10'
      return item
    }
    let details = 0
    const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
      if (endpoint === 'api/conversation/sync')
        return { changed_ids: ['1'], sync_token: 'next', full: false, has_more: false } as never
      if (endpoint === 'api/conversation/list')
        return { items: [], next_cursor: '0:0', has_more: false } as never
      expect(endpoint).toBe('api/conversation/details')
      if (++details === 1) return delayed
      return { items: [newer(2)] } as never
    })
    const loading = mode === 'refresh' ? chat.refreshConversations(['1']) : chat.loadConversations()
    await vi.waitFor(() => expect(details).toBe(1))
    chat.receive({
      conv_id: '1',
      msg_seq: '8',
      change_seq: '8',
      msg_type: 11,
      body: JSON.stringify({ operation: 1, read_seq: '8' }),
    } as never)
    expect(chat.unread).toBe('4')
    release({ items: [newer(3)] } as never)
    await loading
    await vi.waitFor(() => expect(chat.unread).toBe('6'))
    expect(chat.conversations.find((item) => item.conversation.conv_id === '1')?.unread_count).toBe(
      2,
    )
    expect(details).toBe(2)
    expect(request).toHaveBeenCalledWith('api/conversation/details', { conv_ids: ['1'] })
    const saved = await cache.readChatCache('42')
    expect(
      saved?.conversations.find((item) => item.conversation.conv_id === '1')?.unread_count,
    ).toBe(2)
    expect(saved?.unread).toBe('6')
    expect(saved?.syncToken).toBe(mode === 'sync' ? 'next' : 'previous')
    expect(saved?.conversationReads?.['1']).toBe('8')
    chat.reset()
  },
)
