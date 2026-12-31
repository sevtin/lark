// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { pb_history } from '../src/api/contracts'
import { api } from '../src/api/client'
import { chat } from '../src/stores/chat'
import {
  MessageAuditService,
  compareMessageSnapshot,
  MessageAuditDifference,
} from '../src/models/message-audit'
import type { MessageAuditSnapshot } from '../src/models/message-store'
import type { MessageRemote } from '../src/models/message-remote'
import { message, setupMessages } from './helpers/message-fixture'
const position = {
  server_epoch: 'test',
  access_fingerprint: 'access',
  observed_event_seq: '1',
  current_msg_seq: '100',
  history_lower_seq: '0',
}
const snapshot = (seqs: string[]): MessageAuditSnapshot => ({
  holes: [],
  records: seqs.map((seq) => ({
    seq,
    message: message(seq),
    availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE,
    needsReconcile: false,
  })),
})
afterEach(() => {
  chat.reset()
  vi.restoreAllMocks()
})
it('reports physical differences without treating numeric gaps as missing', () => {
  const local = snapshot(['9007199254740999', '2', '7'])
  local.records[1]!.message!.body = 'corrupted'
  expect(
    compareMessageSnapshot(
      local,
      [message('2'), message('5'), message('9007199254740999')],
      position,
    ).issues,
  ).toEqual([
    { seq: '2', kind: MessageAuditDifference.Changed, fields: ['body'] },
    { seq: '5', kind: MessageAuditDifference.Missing, fields: [] },
    { seq: '7', kind: MessageAuditDifference.Extra, fields: [] },
  ])
})
it('excludes deletion, unavailable rows, old boundaries and auxiliary recall origins', () => {
  const local = snapshot(['1', '2', '3', '4', '5', '10'])
  local.records[1]!.personalDeleted = true
  local.records[2]!.availability = pb_history.MessageAvailability.MESSAGE_AVAILABILITY_UNAVAILABLE
  local.records[3]!.needsReconcile = true
  local.records[4]!.availability = pb_history.MessageAvailability.MESSAGE_AVAILABILITY_UNAVAILABLE
  local.records[4]!.message!.body = ''
  const notice = {
    ...message('10'),
    msg_type: 11,
    ref_seq: '5',
    body: JSON.stringify({ operation: 2 }),
  }
  local.records[5]!.message = notice
  expect(
    compareMessageSnapshot(local, [notice], { ...position, history_lower_seq: '1' }),
  ).toMatchObject({ issues: [], localCount: 1 })
})
it.each([
  { visible: true, body: 'retained body', kind: MessageAuditDifference.Extra, fields: [] },
  { visible: true, body: '', kind: MessageAuditDifference.Extra, fields: [] },
  {
    visible: false,
    body: 'retained body',
    kind: MessageAuditDifference.Changed,
    fields: ['body'],
  },
])('reports an invalid recall origin: %j', ({ visible, body, kind, fields }) => {
  const local = snapshot(['5', '10'])
  local.records[0]!.message!.body = body
  local.records[0]!.availability = visible
    ? pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE
    : pb_history.MessageAvailability.MESSAGE_AVAILABILITY_UNAVAILABLE
  const notice = {
    ...message('10'),
    msg_type: 11,
    ref_seq: '5',
    body: JSON.stringify({ operation: 2 }),
  }
  local.records[1]!.message = notice
  expect(compareMessageSnapshot(local, [notice], position)).toMatchObject({
    serverCount: 1,
    localCount: visible ? 2 : 1,
    issues: [{ seq: '5', kind, fields }],
  })
})
it('synchronizes all pages of only the current conversation without changing the display or other conversation state', async () => {
  const { repository, sync, server, request } = await setupMessages()
  server.rows = Array.from({ length: 205 }, (_, i) => message(String(i + 1)))
  await repository.request('91', 2)
  const other = await repository.state('91')
  chat.history.records = [message('999')]
  const progress = vi.fn()
  const result = await new MessageAuditService(api, repository, sync).run(
    '90',
    2,
    () => {},
    progress,
  )
  expect(result).toMatchObject({
    serverCount: 205,
    localCount: 205,
    updatedCount: 205,
    holes: 0,
    issues: [],
  })
  expect(progress).toHaveBeenLastCalledWith({ pages: 3, messages: 205 })
  expect((await repository.auditSnapshot('90', 1000)).records).toHaveLength(205)
  expect(await repository.state('91')).toEqual(other)
  expect(chat.history.records.map((m) => m.msg_seq)).toEqual(['999'])
  expect(
    request.mock.calls.every(
      ([path, req]) =>
        path.startsWith('api/history/') && !!req && 'conv_id' in req && req.conv_id === '90',
    ),
  ).toBe(true)
})
it('checks empty history', async () => {
  const { repository, sync, server } = await setupMessages()
  server.rows = []
  expect(await new MessageAuditService(api, repository, sync).run('90', 2, () => {})).toMatchObject(
    { serverCount: 0, localCount: 0, issues: [], holes: 0 },
  )
})
it('rejects a changing server snapshot', async () => {
  const { repository, sync, server } = await setupMessages()
  const remote = {
    call: vi
      .fn()
      .mockResolvedValue({ position: { ...server.position, observed_event_seq: '999' } }),
  } as unknown as MessageRemote
  await expect(
    new MessageAuditService(remote, repository, sync).run('90', 2, () => {}),
  ).rejects.toThrow('发生变化')
})
it('stops further diagnostic pages on cancellation without stopping ordinary synchronization', async () => {
  const { repository, sync, server } = await setupMessages()
  server.rows = Array.from({ length: 205 }, (_, i) => message(String(i + 1)))
  const task = new AbortController(),
    history = vi.spyOn(sync, 'history')
  await expect(
    new MessageAuditService(api, repository, sync).run(
      '90',
      2,
      () => task.signal.throwIfAborted(),
      () => task.abort(),
    ),
  ).rejects.toThrow()
  expect(history).toHaveBeenCalledTimes(1)
  await expect(sync.request('90', 2)).resolves.toBeUndefined()
})
it('rejects a local snapshot changed during the final probe', async () => {
  const { repository, sync } = await setupMessages(),
    read = repository.auditSnapshot.bind(repository)
  let calls = 0
  vi.spyOn(repository, 'auditSnapshot').mockImplementation(async (...args) => {
    const value = await read(...args)
    if (++calls === 3) value.records[0]!.message!.body = 'concurrent'
    return value
  })
  await expect(
    new MessageAuditService(api, repository, sync).run('90', 2, () => {}),
  ).rejects.toThrow('本地消息发生变化')
})
it('propagates permissions and transport failures without a success report', async () => {
  const { repository, sync } = await setupMessages()
  vi.spyOn(sync, 'history').mockRejectedValue(new Error('forbidden'))
  await expect(
    new MessageAuditService(api, repository, sync).run('90', 2, () => {}),
  ).rejects.toThrow('forbidden')
})
it('enforces snapshot ownership and record limits', async () => {
  const { repository, sync } = await setupMessages()
  await sync.request('90', 2)
  await expect(repository.auditSnapshot('90', 1)).rejects.toThrow('上限')
  const { claimChatCache } = await import('../src/models/chat-cache')
  await claimChatCache(repository.uid)
  await expect(repository.auditSnapshot('90', 100)).rejects.toThrow('接管')
})

it('continues after an empty page that still has a next cursor', async () => {
  const { repository, sync, server } = await setupMessages()
  server.rows = Array.from({ length: 205 }, (_, i) => message(String(i + 1)))
  vi.spyOn(sync, 'history').mockResolvedValueOnce({
    items: [],
    position: server.position,
    has_more: true,
    next_cursor: 'page:206',
  } as never)
  expect(await new MessageAuditService(api, repository, sync).run('90', 2, () => {})).toMatchObject(
    { serverCount: 205, issues: [] },
  )
})
it('rejects looping pagination even when its pages are empty', async () => {
  const { repository, sync, server } = await setupMessages()
  vi.spyOn(sync, 'history').mockResolvedValue({
    items: [],
    position: server.position,
    has_more: true,
    next_cursor: 'same',
  } as never)
  await expect(
    new MessageAuditService(api, repository, sync).run('90', 2, () => {}),
  ).rejects.toThrow('游标未推进')
})
