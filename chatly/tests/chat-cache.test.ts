import { beforeEach, afterEach, expect, it, vi } from 'vitest'
import { IDBFactory, IDBKeyRange } from 'fake-indexeddb'
import type { Conversation } from '../src/models/chat'
const row = (id: string, unread_count = 0) =>
  ({ conversation: { conv_id: id }, settings: {}, unread_count }) as Conversation
beforeEach(() => {
  vi.resetModules()
  vi.stubGlobal('indexedDB', new IDBFactory())
  vi.stubGlobal('IDBKeyRange', IDBKeyRange)
})
afterEach(() => vi.unstubAllGlobals())
it('stores batches with resume cursors, preserves accounts and cleans old generations only at completion', async () => {
  const c = await import('../src/models/chat-cache')
  await c.writeChatCachePage('42', {
    kind: 'conversations',
    items: [row('1', 2), row('2', 3)],
    metadata: { syncToken: 'old' },
  })
  await c.writeChatCachePage('43', {
    kind: 'conversations',
    items: [row('9', 4)],
    metadata: { syncToken: 'other' },
  })
  const progress = { cursor: 'page-1', token: 'candidate', full: true, generation: 'round' }
  await c.writeChatCachePage('42', {
    kind: 'conversations',
    items: [row('1', 5)],
    generation: 'round',
    metadata: { conversationProgress: progress },
  })
  let state = await c.readChatCache('42')
  expect(state?.syncToken).toBe('old')
  expect(state?.conversations).toHaveLength(2)
  expect(state?.conversationSeen).toEqual(['1'])
  expect(state?.conversationProgress).toEqual(progress)
  await c.writeChatCachePage('42', {
    kind: 'conversations',
    items: [row('3', 6)],
    generation: 'round',
    completeFull: true,
    metadata: { syncToken: 'new', conversationProgress: null },
  })
  state = await c.readChatCache('42')
  expect(state?.conversations.map((item) => item.conversation.conv_id)).toEqual(['1', '3'])
  expect(state?.unread).toBe('11')
  expect(state?.syncToken).toBe('new')
  expect(state?.conversationProgress).toBeNull()
  await c.deleteChatCache('42')
  expect(await c.readChatCache('42')).toBeUndefined()
  expect((await c.readChatCache('43'))?.conversations).toHaveLength(1)
})
it('aborts record writes and cursor advancement together on an invalid batch', async () => {
  const c = await import('../src/models/chat-cache')
  await c.writeChatCachePage('42', {
    kind: 'conversations',
    items: [row('1')],
    metadata: { syncToken: 'old' },
  })
  await expect(
    c.writeChatCachePage('42', {
      kind: 'conversations',
      items: [row('2'), row(undefined as never)],
      metadata: { syncToken: 'new' },
    }),
  ).rejects.toThrow()
  const state = await c.readChatCache('42')
  expect(state?.syncToken).toBe('old')
  expect(state?.conversations.map((item) => item.conversation.conv_id)).toEqual(['1'])
})
it('updates one record in a twenty-thousand-record account without replacing the other rows', async () => {
  const c = await import('../src/models/chat-cache')
  await c.writeChatCachePage('42', {
    kind: 'conversations',
    items: Array.from({ length: 20000 }, (_, i) => row(String(i + 1))),
    metadata: { syncToken: 'baseline' },
  })
  await c.writeChatCachePage('42', {
    kind: 'conversations',
    items: [row('10000', 9)],
    removed: ['2'],
  })
  const state = await c.readChatCache('42')
  expect(state?.conversations).toHaveLength(19999)
  expect(
    state?.conversations.find((item) => item.conversation.conv_id === '10000')?.unread_count,
  ).toBe(9)
  expect(state?.syncToken).toBe('baseline')
})

it('retains the full-round marker when a read receipt arrives between full pages', async () => {
  const c = await import('../src/models/chat-cache')
  await c.writeChatCachePage('42', {
    kind: 'conversations',
    items: [row('1', 7)],
    generation: 'round',
    metadata: {
      syncToken: 'old',
      conversationProgress: { cursor: 'next', token: 'candidate', full: true, generation: 'round' },
    },
  })
  // Runtime writes own neither the synchronization cursor nor its generation.
  await c.writeChatCachePage('42', { kind: 'conversations', items: [row('1', 0)] })
  await c.writeChatCachePage('42', {
    kind: 'conversations',
    items: [row('2', 3)],
    generation: 'round',
    completeFull: true,
    metadata: { syncToken: 'candidate', conversationProgress: null },
  })
  const state = await c.readChatCache('42')
  expect(state?.conversations.map((item) => item.conversation.conv_id)).toEqual(['1', '2'])
  expect(state?.unread).toBe('3')
  expect(state?.syncToken).toBe('candidate')
})

it('rejects a superseded window before its full-page writes or cleanup can run', async () => {
  const c = await import('../src/models/chat-cache')
  const ownerA = await c.claimChatCache('42')
  await c.writeChatCachePage('42', {
    owner: ownerA,
    kind: 'conversations',
    items: [row('1')],
    generation: 'round',
    metadata: {
      conversationProgress: { cursor: 'next', token: 'candidate', full: true, generation: 'round' },
    },
  })
  const ownerB = await c.claimChatCache('42')
  const resumed = await c.readChatCache('42', ownerB)
  expect(resumed?.conversationProgress?.generation).toBe('round')
  await expect(
    c.writeChatCachePage('42', {
      owner: ownerA,
      kind: 'conversations',
      items: [row('2')],
      generation: 'old-window',
      completeFull: true,
      metadata: { syncToken: 'wrong', conversationProgress: null },
    }),
  ).rejects.toBeInstanceOf(c.ChatCacheSupersededError)
  await expect(c.markChatCacheRead('42', '1', '7', ownerA)).rejects.toBeInstanceOf(
    c.ChatCacheSupersededError,
  )
  await expect(c.deleteChatCache('42', ownerA)).rejects.toBeInstanceOf(c.ChatCacheSupersededError)
  await c.writeChatCachePage('42', {
    owner: ownerB,
    kind: 'conversations',
    items: [row('2')],
    generation: 'round',
    completeFull: true,
    metadata: { syncToken: 'candidate', conversationProgress: null },
  })
  const state = await c.readChatCache('42', ownerB)
  expect(state?.conversations.map((item) => item.conversation.conv_id)).toEqual(['1', '2'])
  expect(state?.syncToken).toBe('candidate')
  await c.deleteChatCache('42', ownerB)
  await expect(
    c.writeChatCachePage('42', { owner: ownerA, kind: 'conversations', items: [row('3')] }),
  ).rejects.toBeInstanceOf(c.ChatCacheSupersededError)
  await c.writeChatCachePage('42', { owner: ownerB, kind: 'conversations', items: [row('4')] })
  expect(
    (await c.readChatCache('42', ownerB))?.conversations.map((item) => item.conversation.conv_id),
  ).toEqual(['4'])
})
it('merges a confirmed read persisted before its conversation is imported', async () => {
  const c = await import('../src/models/chat-cache')
  await c.markChatCacheRead('42', '1', '7')
  expect((await c.readChatCache('42'))?.conversations).toEqual([])
  const incoming = { ...row('1', 3), last: { conv_id: '1', msg_seq: '7' } } as Conversation
  await c.writeChatCachePage('42', {
    kind: 'conversations',
    items: [incoming],
    generation: 'round',
    completeFull: true,
    metadata: { syncToken: 'candidate' },
  })
  const state = await c.readChatCache('42')
  expect(state?.conversations[0]?.unread_count).toBe(0)
  expect(state?.conversationReads).toEqual({ '1': '7' })
  expect(state?.syncToken).toBe('candidate')
})
it('preserves reads in either concurrent commit order without suppressing newer messages', async () => {
  const c = await import('../src/models/chat-cache')
  for (const [uid, readFirst] of [
    ['42', false],
    ['43', true],
  ] as const) {
    const incoming = { ...row('1', 3), last: { conv_id: '1', msg_seq: '7' } } as Conversation
    const page = () => c.writeChatCachePage(uid, { kind: 'conversations', items: [incoming] })
    const read = () => c.markChatCacheRead(uid, '1', '7')
    await Promise.all(readFirst ? [read(), page()] : [page(), read()])
    expect((await c.readChatCache(uid))?.conversations[0]?.unread_count).toBe(0)
    await c.markChatCacheRead(uid, '1', '5')
    await c.writeChatCachePage(uid, {
      kind: 'conversations',
      items: [{ ...incoming, last: { ...incoming.last!, msg_seq: '8' }, unread_count: 1 }],
    })
    expect((await c.readChatCache(uid))?.conversations[0]?.unread_count).toBe(1)
    expect((await c.readChatCache(uid))?.conversationReads?.['1']).toBe('7')
  }
})
