import { pb_history } from '../src/api/contracts'
// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { chat } from '../src/stores/chat'
import { claimChatCache, writeChatCachePage, readChatCache } from '../src/models/chat-cache'
import { MessageRepository } from '../src/models/message-repository'
import { MessageSyncService } from '../src/models/message-sync'
import { OutgoingCommandService } from '../src/models/outgoing-commands'
import { api, ApiError } from '../src/api/client'
import { setupMessages, message, conversation } from './helpers/message-fixture'
import { displayMessages } from '../src/models/chat'
import {
  messageLimits,
  MessageSyncResultCode,
  MessageSyncStatus,
} from '../src/models/message-policy'
afterEach(() => {
  chat.reset()
  vi.restoreAllMocks()
})

it('confirms holes inside a ready window instead of relying on calibration status', async () => {
  const { sync, repository, server } = await setupMessages()
  await chat.loadHistory(true)
  const state = (await repository.state('90'))!
  await repository.apply('90', state.requestGeneration, server.position, [], {
    invalidated: { lower_seq: '8', upper_seq: '8' },
  })
  await repository.finishReconcile('90', state.requestGeneration)
  expect((await repository.state('90'))?.status).toBe(MessageSyncStatus.Ready)
  await expect(sync.reconcileWindow('90', 2, '7', '9')).resolves.toBe(true)
  expect(await repository.holes('90')).toEqual([])
})

it('selects the latest visible cached fragment while anchored reads still stop at holes', async () => {
  const { repository, server } = await setupMessages()
  server.rows = Array.from({ length: 200 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  const state = (await repository.state('90'))!
  const position = { ...server.position, current_msg_seq: '1000', observed_event_seq: '1000' }
  for (const coverage of [
    { lower_seq: '801', upper_seq: '1000' },
    { lower_seq: '601', upper_seq: '700' },
  ])
    await repository.apply('90', state.requestGeneration, position, [], { coverage })
  const holes = await repository.holes('90')
  const latest = await repository.cachedHistoryPage('90')
  expect(latest.range).toEqual({ lower: '151', upper: '200' })
  expect(latest.items.at(-1)?.msg_seq).toBe('200')
  expect(latest.gap).toBe(true)
  expect(await repository.historyPage('90')).toMatchObject({
    items: [],
    range: { lower: '801', upper: '1000' },
    hasMore: true,
  })
  expect(await repository.historyPage('90', '801')).toMatchObject({
    confirmed: false,
    gap: true,
    items: [],
  })
  expect(await repository.historyPage('90', '701')).toMatchObject({
    range: { lower: '601', upper: '700' },
    confirmed: true,
    items: [],
    hasMore: true,
  })
  expect(await repository.holes('90')).toEqual(holes)
  await repository.apply('90', state.requestGeneration, position, [], {
    coverage: { lower_seq: '151', upper_seq: '200' },
  })
  expect(await repository.cachedHistoryPage('90')).toMatchObject({
    items: [],
    range: { lower: '801', upper: '1000' },
    hasMore: true,
  })
})

it('stops a visible-fragment scan when its consumer leaves the window', async () => {
  const { server, sync, request } = await setupMessages()
  server.rows = Array.from({ length: 200 }, (_, i) => message(String(i + 1)))
  request.mockImplementation(async (endpoint, req) => {
    const page = await server.call(endpoint, req)
    if (endpoint === 'api/history/list') page.items = []
    return page
  })
  for await (const page of sync.visibleHistoryPages('90', 2, { limit: 50 })) {
    expect(page.has_more).toBe(true)
    break
  }
  expect(request.mock.calls.filter(([endpoint]) => endpoint === 'api/history/list')).toHaveLength(1)
})

it('rejects a repeated cursor while scanning filtered history', async () => {
  const { server, sync, request } = await setupMessages()
  server.rows = Array.from({ length: 200 }, (_, i) => message(String(i + 1)))
  request.mockImplementation(async (endpoint, req) => {
    const page = await server.call(endpoint, req)
    if (endpoint === 'api/history/list') {
      page.items = []
      page.has_more = true
      page.next_cursor = 'page:151'
    }
    return page
  })
  const pages = sync.visibleHistoryPages('90', 2, { limit: 50 })
  await pages.next()
  await expect(pages.next()).rejects.toThrow('历史续页未推进')
})

it('continues bounded window confirmation from persisted holes across calls', async () => {
  const { sync, repository, server, request } = await setupMessages()
  server.rows = Array.from({ length: 1000 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  request.mockClear()
  await expect(sync.reconcileWindow('90', 2, '1', '1000')).resolves.toBe(false)
  expect(request.mock.calls).toHaveLength(messageLimits.backwardPageBudget)
  const firstRemaining = (await repository.holes('90')).at(-1)!.upper
  request.mockClear()
  await sync.reconcileWindow('90', 2, '1', '1000')
  expect((request.mock.calls[0]![1] as { seq: string }).seq).toBe(
    String(BigInt(firstRemaining) + 1n),
  )
  await expect(sync.reconcileWindow('90', 2, '1', '1000')).resolves.toBe(true)
  expect(await repository.holes('90')).toEqual([])
})

it('finishes reconciliation when its cursor reaches the inclusive upper bound', async () => {
  const { repository, server, sync } = await setupMessages()
  await chat.loadHistory(true)
  const state = (await repository.state('90'))!
  await repository.apply('90', state.requestGeneration, server.position, [], {
    invalidated: { lower_seq: '1', upper_seq: '9' },
  })
  await repository.apply(
    '90',
    state.requestGeneration,
    server.position,
    server.rows.map((row) => ({
      msg_seq: row.msg_seq,
      availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE,
      message: row,
    })),
    { reconcileAfter: '9', completed: state.syncRequested },
  )
  expect(await repository.reconcileBatch('90')).toEqual([])
  await sync.resume()
  expect((await repository.state('90'))?.status).toBe('ready')
})

it('keeps a requested history anchor and direction when replacing an invalid baseline', async () => {
  const { server, sync, repository, request } = await setupMessages()
  server.rows = [message('1'), message('7'), message('9')]
  await chat.loadHistory(true)
  await repository.reset('90')
  request.mockClear()
  const page = await sync.history('90', 2, {
    seq: '7',
    direction: 'backward',
    limit: 1,
    cursor: 'previous-read-scope',
  })
  expect(page.items.map((row) => row.msg_seq)).toEqual(['1'])
  expect(request.mock.calls.at(-1)?.[1]).toMatchObject({
    seq: '7',
    direction: 'backward',
    limit: 1,
  })
  expect((request.mock.calls.at(-1)?.[1] as any).cursor).toBeUndefined()
})

it('does not join disconnected cached slices across a hole while paging backwards', async () => {
  const { repository, server } = await setupMessages()
  await chat.loadHistory(true)
  const state = (await repository.state('90'))!
  await repository.apply('90', state.requestGeneration, server.position, [], {
    invalidated: { lower_seq: '8', upper_seq: '8' },
  })
  expect((await repository.historyPage('90')).items.map((row) => row.msg_seq)).toEqual(['9'])
  expect(await repository.historyPage('90', '9')).toMatchObject({
    items: [],
    nextSeq: '9',
    hasMore: true,
    gap: true,
  })
  expect((await repository.messages('90', '8')).map((row) => row.msg_seq)).toEqual(['7'])
})

it('continues later conversation recovery after one worker encounters a read failure', async () => {
  const { sync, repository, server, request } = await setupMessages()
  const ids = Array.from({ length: messageLimits.syncConcurrency + 2 }, (_, i) => String(1000 + i))
  for (const id of ids) await repository.request(id, 2)
  request.mockImplementation(async (endpoint, req: any) => {
    if (req?.conv_id === ids[0]) throw new Error('one conversation unavailable')
    return server.call(endpoint, req)
  })
  await expect(sync.resume()).rejects.toThrow('one conversation unavailable')
  for (const id of ids.slice(1)) {
    const state = (await repository.state(id))!
    expect(state.syncCompleted).toBe(state.syncRequested)
  }
})

it.each([
  [MessageSyncResultCode.PermissionDenied, MessageSyncStatus.Forbidden],
  [MessageSyncResultCode.NotFound, MessageSyncStatus.Forbidden],
  [MessageSyncResultCode.InvalidCheckpoint, MessageSyncStatus.Resetting],
  [MessageSyncResultCode.AccessChanged, MessageSyncStatus.Resetting],
])('keeps background recovery running after persisted transition %s', async (code, status) => {
  const { sync, repository, server, request } = await setupMessages()
  await repository.request('90', 2)
  await repository.request('91', 2)
  request.mockImplementation(async (endpoint, req: any) => {
    if (req?.conv_id === '90') throw new ApiError(Number(code), 'expected recovery transition')
    return server.call(endpoint, req)
  })
  await expect(sync.resume()).resolves.toBeUndefined()
  expect((await repository.state('90'))?.status).toBe(status)
  const recovered = (await repository.state('91'))!
  expect(recovered.syncCompleted).toBe(recovered.syncRequested)
  await expect(sync.request('90', 2, true)).rejects.toThrow('expected recovery transition')
})

it('still rejects an epoch change during background recovery', async () => {
  const { sync, repository, request } = await setupMessages()
  await repository.request('90', 2)
  request.mockRejectedValue(new ApiError(MessageSyncResultCode.EpochChanged, 'epoch changed'))
  await expect(sync.resume()).rejects.toThrow('epoch changed')
  await expect(sync.request('91', 2)).rejects.toThrow('已停止')
})
it('stores sparse int64 sequences exactly and closes the scanned gap', async () => {
  const { server, repository } = await setupMessages()
  server.rows = [message('9007199254740993'), message('9223372036854775807')]
  await chat.loadHistory(true)
  expect((await repository.messages('90')).map((row) => row.msg_seq)).toEqual([
    '9007199254740993',
    '9223372036854775807',
  ])
  expect(await repository.holes('90')).toEqual([])
})
it('rolls back messages and tokens together when a later row fails validation', async () => {
  const { repository, server } = await setupMessages()
  await chat.loadHistory(true)
  const state = (await repository.state('90'))!
  await expect(
    repository.apply(
      '90',
      state.requestGeneration,
      { ...server.position, observed_event_seq: '2' },
      [
        {
          msg_seq: '20',
          availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE,
          message: message('20'),
        },
        {
          msg_seq: '7',
          availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE,
          message: { ...message('7'), change_seq: '0' },
        },
      ],
      { token: 'must-not-commit' },
    ),
  ).rejects.toThrow('版本倒退')
  expect((await repository.state('90'))?.token).toBe(state.token)
  expect((await repository.messages('90')).map((row) => row.msg_seq)).toEqual(['7', '9'])
})
it('reopens invalidated coverage even when the newly visible position has no local row', async () => {
  const { repository, server } = await setupMessages()
  server.rows = [message('9')]
  await chat.loadHistory(true)
  const state = (await repository.state('90'))!
  await repository.apply('90', state.requestGeneration, server.position, [], {
    invalidated: { lower_seq: '1', upper_seq: '9' },
    cursor: '',
    token: 'b1',
    completed: state.syncRequested,
  })
  expect(await repository.holes('90')).toEqual([{ lower: '1', upper: '9' }])
  expect(await repository.reconcileBatch('90')).toEqual(['9'])
  // Position 7 has never been downloaded, but is still discoverable by scanning.
  server.rows = [message('7'), message('9')]
  await chat.loadHistory(true)
  expect((await repository.messages('90')).map((row) => row.msg_seq)).toEqual(['7', '9'])
})

it('confirms individual reconciliation points without closing the gaps between them', async () => {
  const { repository, server, sync } = await setupMessages()
  await chat.loadHistory(true)
  const state = (await repository.state('90'))!
  await repository.apply('90', state.requestGeneration, server.position, [], {
    invalidated: { lower_seq: '1', upper_seq: '9' },
  })
  await repository.apply(
    '90',
    state.requestGeneration,
    server.position,
    [
      {
        msg_seq: '7',
        availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_UNAVAILABLE,
        message: undefined as never,
      },
      {
        msg_seq: '9',
        availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE,
        message: message('9'),
      },
    ],
    { reconcileAfter: '9' },
  )
  await repository.finishReconcile('90', state.requestGeneration)
  expect(await repository.holes('90')).toEqual([
    { lower: '1', upper: '6' },
    { lower: '8', upper: '8' },
  ])
  expect(await sync.tail('90', 2, '9')).toBe(true)
  expect((await repository.messages('90')).map((row) => row.msg_seq)).toEqual(['9'])
  // A newly visible position inside the current window is discovered even
  // though the newest cached message already equals head.
  server.rows = [message('8'), message('9')]
  await sync.tail('90', 2, '9', '7')
  expect((await repository.messages('90')).map((row) => row.msg_seq)).toEqual(['8', '9'])
  expect(await repository.holes('90')).toEqual([{ lower: '1', upper: '6' }])
})

it('preserves original recall metadata through authoritative history coverage', async () => {
  const { repository, server, sync } = await setupMessages()
  await chat.loadHistory(true)
  server.rows = [
    message('9'),
    {
      ...message('20'),
      msg_type: 11,
      ref_seq: '7',
      srv_ts: 1700000100000,
      body: JSON.stringify({ operation: 2, ref_seq: '7' }),
    },
  ]
  await sync.history('90', 2)
  const original = displayMessages(await repository.messages('90')).find(
    (row) => row.msg_seq === '7',
  )!
  expect(original.srv_ts).toBe(message('7').srv_ts)
  expect(original.sender_uid).toBe(message('7').sender_uid)
  expect(original.status).toBe(1)
  expect(original.body).not.toBe(message('7').body)
})

it('keeps a revoked position pending calibration when List omits it, then honors unavailable', async () => {
  const { repository, server } = await setupMessages()
  await chat.loadHistory(true)
  const state = (await repository.state('90'))!
  const position = { ...server.position, observed_event_seq: '20' }
  await repository.apply('90', state.requestGeneration, position, [
    {
      msg_seq: '7',
      availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_REVOKED,
      message: { ...message('7'), status: 1, body: '', change_seq: '20' },
    },
  ])
  await repository.apply('90', state.requestGeneration, position, [], {
    invalidated: { lower_seq: '1', upper_seq: '9' },
  })
  await repository.apply('90', state.requestGeneration, position, [], {
    coverage: { lower_seq: '1', upper_seq: '9' },
  })
  expect(await repository.reconcileBatch('90')).toEqual(['7'])
  expect((await repository.historyWindow('90', { lower: '1', upper: '9' })).items).toEqual([])
  await repository.apply(
    '90',
    state.requestGeneration,
    position,
    [
      {
        msg_seq: '7',
        availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_UNAVAILABLE,
        message: undefined as never,
      },
    ],
    { reconcileAfter: '7' },
  )
  expect(await repository.reconcileBatch('90')).toEqual([])
  expect((await repository.historyWindow('90', { lower: '1', upper: '9' })).items).toEqual([])
})

it('removes a confirmed revoked position when the history lower bound advances', async () => {
  const { repository, server } = await setupMessages()
  await chat.loadHistory(true)
  const state = (await repository.state('90'))!
  await repository.apply('90', state.requestGeneration, server.position, [
    {
      msg_seq: '7',
      availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_REVOKED,
      message: { ...message('7'), status: 1, body: '' },
    },
  ])
  await repository.apply(
    '90',
    state.requestGeneration,
    {
      ...server.position,
      history_lower_seq: '7',
    },
    [],
  )
  expect(
    (await repository.historyWindow('90', { lower: '1', upper: '9' })).items.map(
      (row) => row.msg_seq,
    ),
  ).toEqual(['9'])
  const row = (await repository.auditSnapshot('90', 10)).records.find((row) => row.seq === '7')!
  expect(row.message).toBeUndefined()
  expect(row.availability).toBe(pb_history.MessageAvailability.MESSAGE_AVAILABILITY_UNAVAILABLE)
})

it('shares the concurrency limit across live and resumed conversation work', async () => {
  const { repository, request, server, sync } = await setupMessages()
  const ids = Array.from({ length: messageLimits.syncConcurrency * 2 }, (_, i) => String(1000 + i))
  let release!: () => void
  const gate = new Promise<void>((resolve) => {
    release = resolve
  })
  let active = 0,
    peak = 0
  request.mockImplementation(async (endpoint, req) => {
    if (endpoint === 'api/history/list') {
      active++
      peak = Math.max(peak, active)
      await gate
      active--
    }
    return server.call(endpoint, req)
  })
  for (const id of ids.slice(0, messageLimits.syncConcurrency)) await repository.request(id, 2)
  const work = Promise.all([
    sync.resume(),
    ...ids.slice(messageLimits.syncConcurrency).map((id) => sync.history(id, 2)),
  ])
  try {
    await vi.waitFor(() => expect(active).toBe(messageLimits.syncConcurrency))
  } finally {
    release()
  }
  await work
  expect(peak).toBe(messageLimits.syncConcurrency)
})
it('does not complete notifications registered while the current round is in flight', async () => {
  const { repository, server, request, sync } = await setupMessages()
  await chat.loadHistory(true)
  let calls = 0
  request.mockImplementation(async (endpoint, req) => {
    if (endpoint === 'api/history/sync' && calls++ === 0) await repository.request('90', 2)
    return server.call(endpoint, req)
  })
  await sync.request('90', 2)
  const state = (await repository.state('90'))!
  expect(state.syncCompleted).toBe(state.syncRequested)
  expect(calls).toBe(2)
})
it('rejects old account owners and old request generations before committing bodies', async () => {
  const { repository, server, uid } = await setupMessages()
  await chat.loadHistory(true)
  const state = (await repository.state('90'))!
  await repository.reset('90')
  await expect(
    repository.apply('90', state.requestGeneration, server.position, []),
  ).rejects.toThrow('已失效')
  await claimChatCache(uid)
  await expect(repository.request('90', 2)).rejects.toThrow('其他窗口接管')
  await expect(repository.findOutgoing('missing')).rejects.toThrow('其他窗口接管')
})
it('keeps the first retry deadline across service restart and never resends after expiry', async () => {
  const { repository, server, sync } = await setupMessages()
  let now = 1000
  const service = new OutgoingCommandService(
    api,
    repository,
    sync,
    'test',
    () => {},
    () => now,
  )
  const id = crypto.randomUUID()
  await service.submit('api/msg/send', {
    conv_id: '90',
    conv_type: 2,
    cli_msg_id: id,
    msg_type: 1,
    body: '{"content":"hello"}',
  })
  const first = (await repository.outgoing())[0]!
  now = first.deadline! + 1
  const restarted = new OutgoingCommandService(
    api,
    repository,
    sync,
    'test',
    () => {},
    () => now,
  )
  await restarted.resume()
  const command = (await repository.outgoing())[0]!
  expect(command.state).toBe('needs_confirmation')
  expect(command.deadline).toBe(first.deadline)
  expect(server.sent).toEqual([id])
})

it.each(['expiry', 'clock rollback'])(
  'does not retry after %s during the authorization query',
  async (reason) => {
    const { repository, server, sync } = await setupMessages()
    let now = 1000
    const service = new OutgoingCommandService(
      api,
      repository,
      sync,
      'test',
      () => {},
      () => now,
    )
    const id = crypto.randomUUID()
    await service.submit('api/msg/send', {
      conv_id: '90',
      conv_type: 2,
      cli_msg_id: id,
      msg_type: 1,
      body: '{"content":"hello"}',
    })
    const first = (await repository.outgoing())[0]!
    now = first.deadline! - 1
    const history = sync.history.bind(sync)
    vi.spyOn(sync, 'history').mockImplementation(async (...args) => {
      const page = await history(...args)
      now = reason === 'expiry' ? first.deadline! : first.lastAttempt! - 1
      return page
    })
    await service.retry(id)
    expect(server.sent).toEqual([id])
    expect((await repository.outgoing())[0]?.state).toBe('needs_confirmation')
    expect((await repository.outgoing())[0]?.deadline).toBe(first.deadline)
  },
)
it('preserves a persisted cursor across service restart and then checks newer notifications', async () => {
  const { repository, server, request } = await setupMessages()
  await chat.loadHistory(true)
  const state = (await repository.state('90'))!
  await repository.request('90', 2)
  await repository.apply('90', state.requestGeneration, server.position, [], {
    cursor: 'saved-page',
  })
  const cursors: string[] = []
  request.mockImplementation(async (endpoint, req) => {
    if (endpoint === 'api/history/sync') cursors.push((req as any).cursor || '')
    return server.call(endpoint, req)
  })
  const restarted = new MessageSyncService(api, repository, 'test', () => {})
  await restarted.resume()
  expect(cursors).toEqual(['saved-page', ''])
  expect((await repository.state('90'))?.cursor).toBe('')
})

it('keeps a confirmed personal-delete barrier across later edited or recalled responses', async () => {
  const { repository, server, outgoing } = await setupMessages()
  await chat.loadHistory(true)
  const id = crypto.randomUUID()
  await outgoing.submit('api/msg/delete', {
    conv_id: '90',
    conv_type: 2,
    msg_seq: '7',
    request_uuid: id,
  })
  server.commands.set(id, {
    state: pb_history.CommandResultState.COMMAND_RESULT_COMMITTED,
    msg_seq: '7',
    srv_msg_id: '7',
    result_code: 0,
    result_msg: '',
  })
  await outgoing.resume()
  const state = (await repository.state('90'))!
  await repository.apply('90', state.requestGeneration, server.position, [
    {
      msg_seq: '7',
      availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE,
      message: { ...message('7'), change_seq: '999' },
    },
    {
      msg_seq: '10',
      availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE,
      message: { ...message('10'), msg_type: 11, ref_seq: '7' },
    },
  ])
  expect((await repository.messages('90')).map((row) => row.msg_seq)).not.toContain('7')
  expect((await repository.messages('90')).map((row) => row.msg_seq)).not.toContain('10')
})

it('restores saved history offline while keeping network submission closed', async () => {
  const { repository } = await setupMessages()
  await chat.loadHistory(true)
  Object.assign(chat, { messageSync: null, outgoingCommands: null })
  chat.clearMessages()
  await chat.loadHistory(true)
  expect(chat.messages.map((row) => row.msg_seq)).toEqual(['7', '9'])
  expect(chat.error).toContain('本地已保存')
  await expect(
    chat.command('api/msg/send', {
      conv_id: '90',
      conv_type: 2,
      cli_msg_id: crypto.randomUUID(),
      msg_type: 1,
      body: '{"content":"offline"}',
    }),
  ).rejects.toThrow('服务端代次核对')
  expect((await repository.messages('90')).length).toBe(2)
})

it('commits discovery cursors and existing-message work in the same ownership-checked transaction', async () => {
  const { repository, uid } = await setupMessages()
  await repository.request('90', 2)
  const before = (await repository.state('90'))!.syncRequested
  const page = {
    owner: repository.owner,
    kind: 'conversations' as const,
    items: [conversation()],
    metadata: { syncToken: 'discovered' },
  }
  await writeChatCachePage(uid, page)
  expect((await repository.state('90'))?.syncRequested).toBe(before + 1)
  expect((await readChatCache(uid, repository.owner))?.syncToken).toBe('discovered')
  const owner = await claimChatCache(uid)
  await expect(
    writeChatCachePage(uid, { ...page, metadata: { syncToken: 'must-not-commit' } }),
  ).rejects.toThrow('其他窗口接管')
  expect((await readChatCache(uid, owner))?.syncToken).toBe('discovered')
  expect((await new MessageRepository(uid, owner).state('90'))?.syncRequested).toBe(before + 1)
})

it('coalesces a burst and keeps demand arriving during an in-flight sync', async () => {
  const { server, sync, request, repository } = await setupMessages()
  await chat.loadHistory(true)
  let release!: () => void
  const gate = new Promise<void>((resolve) => {
    release = resolve
  })
  let started = false
  let rounds = 0
  request.mockImplementation(async (endpoint, req) => {
    if (endpoint === 'api/history/sync' && ++rounds === 1) {
      started = true
      await gate
    }
    return server.call(endpoint, req)
  })
  const first = Array.from({ length: 1000 }, () => sync.request('90', 2))
  await vi.waitFor(() => expect(started).toBe(true))
  server.rows.push(message('10', 'arrived during sync'))
  server.event++
  const later = Array.from({ length: 1000 }, () => sync.request('90', 2))
  release()
  await Promise.all([...first, ...later])
  expect(rounds).toBe(2)
  const state = (await repository.state('90'))!
  expect(state.syncCompleted).toBe(state.syncRequested)
  expect(
    (await repository.auditSnapshot('90', 100)).records.some(
      (row) => row.seq === '10' && row.message?.body.includes('arrived during sync'),
    ),
  ).toBe(true)
})

it('releases a failed merged sync so a later notification can recover', async () => {
  const { sync, request, server, repository } = await setupMessages()
  await chat.loadHistory(true)
  request.mockRejectedValueOnce(new Error('offline'))
  const work = Array.from({ length: 100 }, () => sync.request('90', 2))
  expect((await Promise.allSettled(work)).every((result) => result.status === 'rejected')).toBe(
    true,
  )
  request.mockImplementation((endpoint, req) => server.call(endpoint, req))
  await sync.request('90', 2)
  const state = (await repository.state('90'))!
  expect(state.syncRequested).toBe(state.syncCompleted)
})

it('applies a shared permission recovery only once while resume joins an explicit request', async () => {
  const { sync, repository, server, request } = await setupMessages()
  await chat.loadHistory(true)
  const reset = vi.spyOn(repository, 'reset')
  let release!: () => void
  const gate = new Promise<void>((resolve) => {
    release = resolve
  })
  let started = false
  let releaseHistory!: () => void
  const historyGate = new Promise<void>((resolve) => {
    releaseHistory = resolve
  })
  request.mockImplementation(async (endpoint, req) => {
    if (endpoint === 'api/history/sync') {
      started = true
      await gate
      throw new ApiError(MessageSyncResultCode.AccessChanged, 'membership changed')
    }
    const page = await server.call(endpoint, req)
    if (endpoint === 'api/history/list') await historyGate
    return page
  })
  const explicit = sync.request('90', 2).catch((error) => error)
  await vi.waitFor(() => expect(started).toBe(true))
  const recovery = sync.resume()
  // Let resume read the outstanding durable demand before the response arrives.
  await repository.state('90')
  const latest = sync.history('90', 2).catch((error) => error)
  release()
  await Promise.all([explicit, recovery])
  releaseHistory()
  const page = await latest
  expect(page).not.toBeInstanceOf(Error)
  expect(page.items).toHaveLength(2)
  expect(reset).toHaveBeenCalledTimes(1)
})
