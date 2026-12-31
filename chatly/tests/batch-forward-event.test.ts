import { afterEach, expect, it, vi } from 'vitest'
import { chat } from '../src/stores/chat'
afterEach(() => {
  chat.reset()
  vi.useRealTimers()
  vi.restoreAllMocks()
})
it('coalesces completion events into a conversation sync and deduplicates replay', async () => {
  vi.useFakeTimers()
  const sync = vi.spyOn(chat, 'loadConversations').mockResolvedValue(undefined)
  const event = {
    id: '123',
    kind: 'batch_forward_completed' as const,
    request_uuid: '550e8400-e29b-41d4-a716-446655440000',
  }
  chat.receiveEvent(event)
  chat.receiveEvent(event)
  await vi.advanceTimersByTimeAsync(1000)
  expect(sync).toHaveBeenCalledTimes(1)
  chat.receiveEvent({ ...event, id: '124' })
  chat.reset()
  await vi.advanceTimersByTimeAsync(1000)
  expect(sync).toHaveBeenCalledTimes(1)
})
