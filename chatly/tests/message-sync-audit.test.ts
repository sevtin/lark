// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { api, ApiError } from '../src/api/client'
import { pb_history } from '../src/api/contracts'
import { MessageSyncService } from '../src/models/message-sync'
import { MessageSyncResultCode, messageLimits } from '../src/models/message-policy'
import { chat } from '../src/stores/chat'
import { setupMessages, message } from './helpers/message-fixture'

afterEach(() => {
  chat.reset()
  vi.restoreAllMocks()
})

it('recovers a multi-page fixed sync round after its budget and then discovers newer events', async () => {
  const { repository, server, sync, request } = await setupMessages()
  server.rows = Array.from({ length: 50 }, (_, i) => message(String(i + 1)))
  server.event = 50
  await chat.loadHistory(true)
  server.rows = Array.from({ length: 950 }, (_, i) => message(String(i + 1)))
  server.event = 950
  let pages = 0
  request.mockImplementation(async (endpoint, req: any) => {
    if (endpoint !== 'api/history/sync') return server.call(endpoint, req)
    const [through, after] = req.cursor
      ? req.cursor.split(':').slice(1).map(BigInt)
      : [BigInt(server.event), BigInt(req.sync_token.slice(1))]
    const rows = server.rows.filter(
      (row) => BigInt(row.msg_seq) > after && BigInt(row.msg_seq) <= through,
    )
    const items = rows.slice(0, req.limit)
    const more = rows.length > items.length
    const page = {
      position: server.position,
      items: items.map((row) => ({
        msg_seq: row.msg_seq,
        availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE,
        message: row,
      })),
      has_more: more,
      next_cursor: more ? `changes:${through}:${items.at(-1)!.msg_seq}` : '',
      sync_token: more ? '' : `b${through}`,
    }
    // Events arriving after the first page are outside this round's fixed
    // through watermark, even though subsequent pages observe a newer head.
    if (++pages === 1) {
      server.rows.push(...Array.from({ length: 51 }, (_, i) => message(String(951 + i))))
      server.event = 1001
    }
    return page
  })

  await sync.request('90', 2)
  expect(pages).toBe(messageLimits.syncPageBudget)
  const interrupted = (await repository.state('90'))!
  expect(interrupted.cursor).toBe('changes:950:850')
  expect(interrupted.token).toBe('b50')
  expect(interrupted.syncRequested).toBeGreaterThan(interrupted.syncCompleted)

  sync.stop()
  const recovered = new MessageSyncService(api, repository, 'test', () => {})
  await recovered.resume()
  const state = (await repository.state('90'))!
  expect(state.cursor).toBe('')
  expect(state.token).toBe('b1001')
  expect(state.syncCompleted).toBe(state.syncRequested)
  const snapshot = await repository.auditSnapshot('90', 2000)
  expect(snapshot.records.map((row) => row.seq)).toEqual(server.rows.map((row) => row.msg_seq))

  // Sync confirms individual states, not the unscanned numeric intervals.
  // Range reads must still be able to close every remaining hole after restart.
  for (let pass = 0; pass < 4 && (await repository.holes('90')).length; pass++)
    await recovered.reconcileWindow('90', 2, '1', '1001')
  expect(await repository.holes('90')).toEqual([])
  expect((await repository.historyPage('90', undefined, 2000)).items).toHaveLength(1001)
})

it('keeps a history cursor fixed while a newer head is discovered between backward pages', async () => {
  const { repository, server, sync } = await setupMessages()
  server.rows = Array.from({ length: 100 }, (_, i) => message(String(i + 1)))
  server.event = 100
  const first = await sync.history('90', 2, { limit: 50 })
  server.rows.push(...Array.from({ length: 50 }, (_, i) => message(String(101 + i))))
  server.event = 150
  // This older anchor also lies below the cursor's original upper bound.
  // The fixture's exclusive anchor therefore matches the server's fixed range.
  await sync.history('90', 2, { cursor: first.next_cursor, direction: 'backward', limit: 50 })
  expect((await repository.state('90'))?.head).toBe('150')
  expect(await repository.holes('90')).toEqual([{ lower: '101', upper: '150' }])
  await sync.request('90', 2)
  await sync.tail('90', 2, '100', '1')
  expect(await repository.holes('90')).toEqual([])
  expect(
    (await repository.historyPage('90', undefined, 200)).items.map((row) => row.msg_seq),
  ).toEqual(server.rows.map((row) => row.msg_seq))
})

it('resumes from the last committed sync cursor after a later page fails', async () => {
  const { repository, server, sync, request } = await setupMessages()
  await chat.loadHistory(true)
  const oldToken = (await repository.state('90'))!.token
  server.rows.push(message('10'), message('11'))
  server.event++
  let fail = true
  request.mockImplementation(async (endpoint, req: any) => {
    if (endpoint !== 'api/history/sync') return server.call(endpoint, req)
    if (req.sync_token !== oldToken)
      return {
        position: server.position,
        items: [],
        has_more: false,
        next_cursor: '',
        sync_token: `b${server.event}`,
      }
    if (req.cursor && fail) throw new Error('temporary page failure')
    const row = server.rows.find((row) => row.msg_seq === (req.cursor ? '11' : '10'))!
    return {
      position: server.position,
      items: [
        {
          msg_seq: row.msg_seq,
          availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE,
          message: row,
        },
      ],
      has_more: !req.cursor && req.sync_token === oldToken,
      next_cursor: !req.cursor && req.sync_token === oldToken ? 'second-page' : '',
      sync_token: req.cursor || req.sync_token !== oldToken ? `b${server.event}` : '',
    }
  })
  await expect(sync.request('90', 2)).rejects.toThrow('temporary page failure')
  expect((await repository.state('90'))?.cursor).toBe('second-page')
  expect((await repository.state('90'))?.token).toBe(oldToken)
  fail = false
  await sync.resume()
  expect((await repository.state('90'))?.cursor).toBe('')
  expect((await repository.auditSnapshot('90', 100)).records.map((row) => row.seq)).toEqual([
    '7',
    '9',
    '10',
    '11',
  ])
})

it('rebuilds an expired history continuation while preserving its explicit older anchor', async () => {
  const { repository, server, sync, request } = await setupMessages()
  server.rows = Array.from({ length: 120 }, (_, i) => message(String(i + 1)))
  server.event = 120
  const first = await sync.history('90', 2, { limit: 50 })
  request.mockRejectedValueOnce(new ApiError(MessageSyncResultCode.InvalidCheckpoint, 'expired'))
  await expect(
    sync.history('90', 2, {
      seq: first.next_seq,
      cursor: first.next_cursor,
      direction: 'backward',
      limit: 50,
    }),
  ).rejects.toThrow('expired')
  const older = await sync.history('90', 2, {
    seq: first.next_seq,
    cursor: first.next_cursor,
    direction: 'backward',
    limit: 50,
  })
  expect(older.items.map((row) => row.msg_seq)).toEqual(
    Array.from({ length: 50 }, (_, i) => String(70 - i)),
  )
  await sync.reconcileWindow('90', 2, '21', '120')
  expect(
    (await repository.historyPage('90', undefined, 100)).items.map((row) => row.msg_seq),
  ).toEqual(Array.from({ length: 100 }, (_, i) => String(21 + i)))
})
