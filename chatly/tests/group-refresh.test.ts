// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { chat } from '../src/stores/chat'
import { api } from '../src/api/client'
import { writeChatCachePage, deleteChatCache } from '../src/models/chat-cache'
import type { dto_group } from '../src/api/contracts'
vi.mock('../src/models/chat-cache', () => ({
  writeChatCachePage: vi.fn().mockResolvedValue(undefined),
  deleteChatCache: vi.fn().mockResolvedValue(undefined),
  ChatCacheSupersededError: class extends Error {},
}))
afterEach(() => {
  chat.reset()
  vi.restoreAllMocks()
  vi.clearAllMocks()
})
const old = { conv_id: '90', conv_name: 'Old group', member_count: 3 } as dto_group.Conversation
const updated = { ...old, conv_name: 'Updated group', member_count: 2 }
it('persists shared group details and refreshes the selected chat without advancing list cursors', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
  chat.groups = [old]
  vi.spyOn(api, 'call').mockResolvedValue(updated as never)
  const refresh = vi.spyOn(chat, 'refreshConversations').mockResolvedValue()
  await expect(chat.refreshGroup('90')).resolves.toEqual(updated)
  expect(chat.groups).toEqual([updated])
  expect(refresh).toHaveBeenCalledWith(['90'])
  expect(writeChatCachePage).toHaveBeenCalledWith('42', {
    owner: undefined,
    kind: 'groups',
    items: [updated],
  })
})
it('ignores a group response from the account before logout', async () => {
  let finish!: (value: never) => void
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
  const called = vi
    .spyOn(api, 'call')
    .mockImplementation(() => new Promise((resolve) => (finish = resolve)) as never)
  const refresh = vi.spyOn(chat, 'refreshConversations').mockResolvedValue()
  const pending = chat.refreshGroup('90')
  await vi.waitFor(() => expect(called).toHaveBeenCalledOnce())
  chat.reset()
  finish(updated as never)
  await expect(pending).resolves.toBeNull()
  expect(chat.groups).toEqual([])
  expect(writeChatCachePage).not.toHaveBeenCalled()
  expect(refresh).not.toHaveBeenCalled()
})

it('coalesces duplicate group refreshes and waits for them before clearing list caches', async () => {
  let finish!: (value: never) => void
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
  const called = vi
    .spyOn(api, 'call')
    .mockImplementation(() => new Promise((resolve) => (finish = resolve)) as never)
  const first = chat.refreshGroup('90')
  const second = chat.refreshGroup('90')
  expect(second).toBe(first)
  await vi.waitFor(() => expect(called).toHaveBeenCalledOnce())
  const clearing = chat.clearListCache()
  expect(deleteChatCache).not.toHaveBeenCalled()
  finish(updated as never)
  await vi.waitFor(() => expect(deleteChatCache).toHaveBeenCalledOnce())
  await first
  await clearing
  expect(deleteChatCache).toHaveBeenCalledOnce()
  expect(chat.groups).toEqual([])
})

it('does not start a queued fresh group read after logout', async () => {
  let finish!: (value: never) => void
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
  const called = vi.spyOn(api, 'call').mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = resolve
      }) as never,
  )
  const first = chat.refreshGroup('90')
  await vi.waitFor(() => expect(called).toHaveBeenCalledOnce())
  const fresh = chat.refreshGroup('90', { fresh: true })
  chat.reset()
  finish(old as never)
  await expect(first).resolves.toBeNull()
  await expect(fresh).resolves.toBeNull()
  expect(called).toHaveBeenCalledOnce()
  expect(chat.groups).toEqual([])
})

it('performs the fresh group read even if the earlier request failed', async () => {
  let fail!: (error: Error) => void
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
  const called = vi
    .spyOn(api, 'call')
    .mockImplementationOnce(
      () =>
        new Promise((_, reject) => {
          fail = reject
        }) as never,
    )
    .mockResolvedValue(updated as never)
  vi.spyOn(chat, 'refreshConversations').mockResolvedValue()
  const first = chat.refreshGroup('90')
  const rejected = expect(first).rejects.toThrow('old request failed')
  await vi.waitFor(() => expect(called).toHaveBeenCalledOnce())
  const fresh = chat.refreshGroup('90', { fresh: true })
  fail(new Error('old request failed'))
  await rejected
  await expect(fresh).resolves.toEqual(updated)
  expect(called).toHaveBeenCalledTimes(2)
  expect(chat.groups).toEqual([updated])
})
