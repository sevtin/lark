import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { NotificationStore } from '../src/stores/notifications'
import { api } from '../src/api/client'

beforeEach(() =>
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42', session_id: '1' } as never),
)
afterEach(() => vi.restoreAllMocks())
it('refreshes pending lists and clears each badge after requests are handled', async () => {
  const store = new NotificationStore()
  const request = vi.spyOn(api, 'call').mockResolvedValue({ items: [{ request_id: '7' }] } as never)
  await store.refreshAll()
  expect(store.friendPending && store.groupPending).toBe(true)
  expect(request).toHaveBeenCalledWith(
    'api/friend/request_list',
    expect.objectContaining({ pending: true, sent: false }),
  )
  expect(request).toHaveBeenCalledWith(
    'api/group/request_list',
    expect.objectContaining({ conv_id: '0', pending: true, sent: false }),
  )
  request.mockResolvedValue({ items: [] } as never)
  await store.refreshAll()
  expect(store.friendPending || store.groupPending).toBe(false)
})
it('refetches when an event arrives during a request and ignores old-session results', async () => {
  const store = new NotificationStore()
  let resolve!: (value: never) => void
  const request = vi
    .spyOn(api, 'call')
    .mockImplementationOnce(
      () =>
        new Promise((done) => {
          resolve = done
        }) as never,
    )
    .mockResolvedValue({ items: [{ request_id: '7' }] } as never)
  const first = store.refresh('friend')
  const second = store.changed('friend')
  resolve({ items: [] } as never)
  await Promise.all([first, second])
  expect(request).toHaveBeenCalledTimes(2)
  expect(store.friendPending).toBe(true)
  request.mockImplementationOnce(
    () =>
      new Promise((done) => {
        resolve = done
      }) as never,
  )
  const old = store.refresh('friend')
  store.reset()
  resolve({ items: [{ request_id: '8' }] } as never)
  await old
  expect(store.friendPending).toBe(false)
  expect(store.friendRevision).toBe(0)
})
it('keeps one list failure visible when the other succeeds', async () => {
  const store = new NotificationStore()
  vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/request_list') throw new Error('group unavailable')
    return { items: [] } as never
  })
  await store.refreshAll()
  expect(store.error).toBe('group unavailable')
})
