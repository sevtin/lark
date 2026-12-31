import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { IDBFactory, IDBKeyRange } from 'fake-indexeddb'
import { reactive } from 'vue'

beforeEach(() => {
  vi.resetModules()
  vi.stubGlobal('indexedDB', new IDBFactory())
  vi.stubGlobal('IDBKeyRange', IDBKeyRange)
})
afterEach(() => vi.unstubAllGlobals())

it('restores mention chips with the draft for its account', async () => {
  const { claimChatCache } = await import('../src/models/chat-cache')
  const { MessageRepository } = await import('../src/models/message-repository')
  const first = new MessageRepository('42', await claimChatCache('42'))
  const mentions = [{ uid: '9007199254740993', display_name: '研发🍀' }]
  await first.saveDraft('90', '😀 开会', mentions)
  const restored = new MessageRepository('42', await claimChatCache('42'))
  expect((await restored.drafts())['90']).toBe('😀 开会')
  expect((await restored.draftMentions())['90']).toEqual(mentions)
  await restored.saveDraft('90', '')
  expect((await restored.draftMentions())['90']).toEqual([])
  const other = new MessageRepository('43', await claimChatCache('43'))
  expect(await other.draftMentions()).toEqual({})
})

it('persists reactive mention chips as plain draft data', async () => {
  const { claimChatCache } = await import('../src/models/chat-cache')
  const { MessageRepository } = await import('../src/models/message-repository')
  const repository = new MessageRepository('42', await claimChatCache('42'))
  const mentions = reactive([{ uid: '9007199254740993', display_name: '研发🍀' }])

  await repository.saveDraft('90', '提醒', mentions)

  expect((await repository.draftMentions())['90']).toEqual([
    { uid: '9007199254740993', display_name: '研发🍀' },
  ])
})
