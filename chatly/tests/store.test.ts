// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { chat } from '../src/stores/chat'
import { api, ApiError } from '../src/api/client'
import { pb_history, pb_msg } from '../src/api/contracts'
import { setupMessages, MessageServer, message, conversation } from './helpers/message-fixture'
afterEach(() => {
  chat.reset()
  vi.restoreAllMocks()
})

it('continues filtered latest pages after bounded forward catch-up', async () => {
  const { server, request } = await setupMessages()
  server.rows = Array.from({ length: 200 }, (_, i) => message(String(i + 1)))
  server.event = 200
  await chat.loadHistory(true)
  server.rows = Array.from({ length: 1000 }, (_, i) => message(String(i + 1)))
  server.event = 1000
  request.mockImplementation(async (endpoint, req: any) => {
    const page = await server.call(endpoint, req)
    if (endpoint === 'api/history/sync') {
      page.items = page.items.filter((item: any) => BigInt(item.msg_seq) <= 800n)
    }
    if (endpoint === 'api/history/list' && req.direction !== 'forward' && !req.cursor && !req.seq) {
      // The newest 200 physical records belong to another audience. List's
      // candidate scan ends with a valid empty page and an older continuation.
      return {
        ...page,
        items: [],
        has_more: true,
        next_seq: '801',
        next_cursor: 'page:801',
        covered_range: { lower_seq: '801', upper_seq: '1000' },
      }
    }
    return page
  })
  await chat.sync(false)
  expect(chat.messages.at(-1)?.msg_seq).toBe('800')
  expect(chat.history.more).toBe(true)
  expect(
    request.mock.calls.some(
      ([endpoint, req]: any) => endpoint === 'api/history/list' && req.cursor === 'page:801',
    ),
  ).toBe(true)
})

it('keeps a filtered scan continuation after its budget and resumes older history from it', async () => {
  const { server, request } = await setupMessages()
  server.rows = Array.from({ length: 1000 }, (_, i) => message(String(i + 1)))
  server.event = 1000
  request.mockImplementation(async (endpoint, req: any) => {
    const page = await server.call(endpoint, req)
    if (endpoint === 'api/history/list') {
      const anchor = BigInt(req.cursor?.slice('page:'.length) || req.seq || '0')
      const upper = anchor === 0n ? 1000n : anchor - 1n
      if (upper > 200n) {
        const lower = upper - 199n
        return {
          ...page,
          items: [],
          has_more: true,
          next_seq: String(lower),
          next_cursor: `page:${lower}`,
          covered_range: { lower_seq: String(lower), upper_seq: String(upper) },
        }
      }
    }
    return page
  })
  await chat.loadHistory(true)
  expect(chat.messages).toEqual([])
  expect(chat.history.more).toBe(true)
  expect(chat.history.cursor).toBe('201')
  expect(chat.history.serverCursor).toBe('page:201')
  expect(request.mock.calls.filter(([endpoint]) => endpoint === 'api/history/list')).toHaveLength(4)
  request.mockClear()
  await chat.older()
  expect(
    request.mock.calls.find(([endpoint]) => endpoint === 'api/history/list')?.[1],
  ).toMatchObject({ cursor: 'page:201', seq: '201' })
  expect(chat.messages[0]?.msg_seq).toBe('151')
  expect(chat.messages.at(-1)?.msg_seq).toBe('200')
  expect(chat.history.cursor).toBe('151')
})

it('retains the visible window until a filtered fragment scan finishes', async () => {
  const { server, request } = await setupMessages()
  server.rows = Array.from({ length: 200 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  const retained = chat.messages.map((row) => row.msg_seq)
  server.rows = Array.from({ length: 1000 }, (_, i) => message(String(i + 1)))
  server.event = 1000
  let finish!: () => void
  const gate = new Promise<void>((resolve) => {
    finish = resolve
  })
  let continuing = false
  request.mockImplementation(async (endpoint, req: any) => {
    const page = await server.call(endpoint, req)
    if (endpoint === 'api/history/list') {
      if (!req.cursor)
        return {
          ...page,
          items: [],
          has_more: true,
          next_seq: '801',
          next_cursor: 'page:801',
          covered_range: { lower_seq: '801', upper_seq: '1000' },
        }
      continuing = true
      await gate
    }
    return page
  })
  const loading = chat.loadHistory(true)
  try {
    await vi.waitFor(() => expect(continuing).toBe(true))
    expect(chat.messages.map((row) => row.msg_seq)).toEqual(retained)
  } finally {
    finish()
    await loading
  }
  expect(chat.messages[0]?.msg_seq).toBe('751')
  expect(chat.messages.at(-1)?.msg_seq).toBe('800')
})

it('keeps cached visible history when retrying a partially committed empty-fragment scan', async () => {
  const { server, request } = await setupMessages()
  server.rows = Array.from({ length: 200 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  const retained = chat.messages.map((row) => row.msg_seq)
  let failed = true
  server.rows = Array.from({ length: 1000 }, (_, i) => message(String(i + 1)))
  server.event = 1000
  request.mockImplementation(async (endpoint, req: any) => {
    const page = await server.call(endpoint, req)
    if (endpoint !== 'api/history/list') return page
    if (req.cursor) {
      if (failed) throw new Error('temporary history failure')
      return page
    }
    return {
      ...page,
      items: [],
      has_more: true,
      next_seq: '801',
      next_cursor: 'page:801',
      covered_range: { lower_seq: '801', upper_seq: '1000' },
    }
  })
  await expect(chat.loadHistory(true)).rejects.toThrow('temporary history failure')
  expect(chat.messages.map((row) => row.msg_seq)).toEqual(retained)
  await expect(chat.loadHistory(true)).rejects.toThrow('temporary history failure')
  expect(chat.messages.map((row) => row.msg_seq)).toEqual(retained)
  chat.clearMessages()
  await expect(chat.loadHistory(true)).rejects.toThrow('temporary history failure')
  expect(chat.messages.map((row) => row.msg_seq)).toEqual(retained)
  failed = false
  await chat.loadHistory(true)
  expect(chat.messages.at(-1)?.msg_seq).toBe('800')
})

it('preserves a completed scan boundary independently of older cached visible history', async () => {
  const { server, request } = await setupMessages()
  server.rows = Array.from({ length: 200 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  server.rows = Array.from({ length: 2000 }, (_, i) => message(String(i + 1)))
  server.event = 2000
  request.mockImplementation(async (endpoint, req: any) => {
    const page = await server.call(endpoint, req)
    if (endpoint !== 'api/history/list') return page
    const anchor = BigInt(req.cursor?.slice('page:'.length) || req.seq || '0')
    const upper = anchor === 0n ? 2000n : anchor - 1n
    if (upper <= 200n) return page
    const lower = upper - 199n
    return {
      ...page,
      items: [],
      has_more: true,
      next_seq: String(lower),
      next_cursor: `page:${lower}`,
      covered_range: { lower_seq: String(lower), upper_seq: String(upper) },
    }
  })
  await chat.loadHistory(true)
  expect(chat.messages).toEqual([])
  expect(chat.history.cursor).toBe('1201')
  expect(chat.history.serverCursor).toBe('page:1201')
  await chat.older()
  expect(chat.history.cursor).toBe('401')
  expect(chat.history.serverCursor).toBe('page:401')
  await chat.older()
  expect(chat.messages[0]?.msg_seq).toBe('151')
  expect(chat.messages.at(-1)?.msg_seq).toBe('200')
  expect(chat.history.cursor).toBe('151')
})

it('does not shrink a paginated browsing window when an older refresh returns late', async () => {
  const { server, repository } = await setupMessages()
  server.rows = Array.from({ length: 300 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  await chat.older()
  expect(chat.history.range?.lower).toBe('201')
  let finish!: () => void
  const gate = new Promise<void>((resolve) => {
    finish = resolve
  })
  let captured = false
  const read = repository.historyWindow.bind(repository)
  vi.spyOn(repository, 'historyWindow').mockImplementationOnce(async (...args) => {
    const page = await read(...args)
    captured = true
    await gate
    return page
  })
  const syncing = chat.sync(false)
  try {
    await vi.waitFor(() => expect(captured).toBe(true))
    await chat.older()
    expect(chat.history.range?.lower).toBe('151')
    expect(chat.messages[0]?.msg_seq).toBe('151')
  } finally {
    finish()
    await syncing
  }
  expect(chat.history.range?.lower).toBe('151')
  expect(chat.history.cursor).toBe('151')
  expect(chat.messages[0]?.msg_seq).toBe('151')
  expect(chat.messages).toHaveLength(150)
})

it('fills a deferred edit inside a browsing window without losing its oldest position', async () => {
  const { server, request, repository } = await setupMessages()
  server.rows = Array.from({ length: 300 }, (_, i) => message(String(i + 1)))
  server.event = 300
  let deferred = false
  request.mockImplementation(async (endpoint, req) => {
    const page = await server.call(endpoint, req)
    if (
      endpoint === 'api/history/list' &&
      !deferred &&
      page.items.some((row: any) => row.msg_seq === '175')
    ) {
      // The edit committed after List captured its observation watermark.
      page.items = page.items.filter((row: any) => row.msg_seq !== '175')
      server.rows[174] = { ...message('175', 'edited'), change_seq: '301' }
      server.event = 301
      deferred = true
    }
    return page
  })
  await chat.loadHistory(true)
  await chat.older()
  await chat.older()
  const range = { ...chat.history.range! }
  const cursor = chat.history.cursor
  expect(chat.messages.some((row) => row.msg_seq === '175')).toBe(false)
  expect(chat.messages[0]?.msg_seq).toBe('151')
  await chat.sync(false)
  expect((await repository.messages('90', '301', 200)).some((row) => row.msg_seq === '175')).toBe(
    true,
  )
  expect(chat.messages.find((row) => row.msg_seq === '175')?.body).toBe(server.rows[174]!.body)
  expect(chat.messages[0]?.msg_seq).toBe('151')
  expect(chat.messages).toHaveLength(150)
  expect(chat.history.range).toEqual(range)
  expect(chat.history.cursor).toBe(cursor)
  server.rows.push({ ...message('301'), change_seq: '302' })
  server.event = 302
  await chat.sync(false)
  expect(chat.messages).toHaveLength(150)
  expect(chat.messages.at(-1)?.msg_seq).toBe('300')
})

it('retains a recalled browsing position across unrelated deletion and removes it after its own deletion', async () => {
  const { server, request } = await setupMessages()
  server.event = 10
  await chat.loadHistory(true)
  chat.history.setFollowing(false)
  const origin = { ...message('7'), status: 1, body: '', change_seq: '21' }
  const notice = {
    ...message('20'),
    msg_type: 11,
    ref_seq: '7',
    change_seq: '21',
    body: JSON.stringify({ operation: 2, ref_seq: '7' }),
  }
  server.rows = [origin, message('9'), notice]
  server.event = 21
  let deleted = false
  request.mockImplementation(async (endpoint, req) => {
    const result = await server.call(endpoint, req)
    if (endpoint === 'api/history/list')
      result.items = result.items.filter((row: any) => row.status !== 1)
    if (endpoint === 'api/history/sync' || endpoint === 'api/history/batch_get') {
      for (const item of result.items)
        if (item.message?.status === 1)
          item.availability = pb_history.MessageAvailability.MESSAGE_AVAILABILITY_REVOKED
      if (deleted && endpoint === 'api/history/sync')
        result.invalidated_range = { lower_seq: '1', upper_seq: '20' }
    }
    return result
  })
  await chat.sync(false)
  expect(chat.messages.find((row) => row.msg_seq === '7')?.status).toBe(1)
  server.rows = [origin, notice]
  server.event = 22
  deleted = true
  await chat.sync(false)
  expect(chat.messages.map((row) => row.msg_seq)).toEqual(['7'])
  expect(chat.messages[0]?.body).toBe('')
  expect(chat.messages[0]?.srv_ts).toBe(message('7').srv_ts)
  expect(chat.history.range).toEqual({ lower: '1', upper: '9' })
  await chat.sync(false)
  expect(chat.messages.map((row) => row.msg_seq)).toEqual(['7'])
  server.rows = []
  // The committed message head does not retreat when records become invisible.
  const position = { ...server.position, current_msg_seq: '20', observed_event_seq: '23' }
  const call = request.getMockImplementation()!
  request.mockImplementation(async (endpoint, req) => ({
    ...(await call(endpoint, req)),
    position,
  }))
  await chat.sync(false)
  expect(chat.messages).toEqual([])
})

it.each([false, true])(
  'does not replace a newly opened latest window with an old refresh (following=%s)',
  async (following) => {
    const { repository, server } = await setupMessages()
    server.rows = Array.from({ length: 200 }, (_, i) => message(String(i + 1)))
    await chat.loadHistory(true)
    if (!following) await chat.older()
    server.rows.push(message('201'))
    let finish!: () => void
    const gate = new Promise<void>((resolve) => {
      finish = resolve
    })
    let captured = false
    const hold = async <T>(reading: Promise<T>): Promise<T> => {
      const value = await reading
      captured = true
      await gate
      return value
    }
    if (following) {
      const read = repository.historyPage.bind(repository)
      vi.spyOn(repository, 'historyPage').mockImplementationOnce((...args) => hold(read(...args)))
    } else {
      const read = repository.historyWindow.bind(repository)
      vi.spyOn(repository, 'historyWindow').mockImplementationOnce((...args) => hold(read(...args)))
    }
    const syncing = chat.sync(false)
    try {
      await vi.waitFor(() => expect(captured).toBe(true))
      await chat.loadHistory(true)
      expect(chat.messages[0]?.msg_seq).toBe('152')
      expect(chat.messages.at(-1)?.msg_seq).toBe('201')
    } finally {
      finish()
      await syncing
    }
    expect(chat.history.following).toBe(true)
    expect(chat.messages[0]?.msg_seq).toBe('152')
    expect(chat.messages.at(-1)?.msg_seq).toBe('201')
  },
)

it('keeps late older-page data in storage without changing the newly opened window', async () => {
  const { repository, server } = await setupMessages()
  server.rows = Array.from({ length: 200 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  let finish!: () => void
  const gate = new Promise<void>((resolve) => {
    finish = resolve
  })
  const read = repository.historyPage.bind(repository)
  let captured = false
  vi.spyOn(repository, 'historyPage').mockImplementation(async (...args) => {
    const page = await read(...args)
    if (args[1] === '201' && args[2] === 100 && !captured) {
      captured = true
      await gate
    }
    return page
  })
  const older = chat.older()
  let latestCursor = ''
  try {
    await vi.waitFor(() => expect(captured).toBe(true))
    await chat.loadHistory(true)
    expect(chat.messages[0]?.msg_seq).toBe('151')
    latestCursor = chat.history.cursor
  } finally {
    finish()
    await older
  }
  expect(chat.messages[0]?.msg_seq).toBe('151')
  expect(chat.history.cursor).toBe(latestCursor)
  expect((await repository.messages('90')).some((row) => row.msg_seq === '101')).toBe(true)
})

it.each([2, 200])(
  'pages from the latest fragment after bounded catch-up (previous count=%s)',
  async (previousCount) => {
    const { server, request } = await setupMessages()
    server.rows = Array.from({ length: previousCount }, (_, i) => message(String(i + 1)))
    await chat.loadHistory(true)
    expect(chat.history.cursor).toBe(previousCount === 200 ? '151' : '1')
    server.rows = Array.from({ length: 1000 }, (_, i) => message(String(i + 1)))
    server.event = 1000
    request.mockImplementation(async (endpoint, req: any) => {
      const result = await server.call(endpoint, req)
      if (endpoint === 'api/history/sync') {
        const changes =
          req.sync_token === 'b1'
            ? result.items.filter((item: any) => BigInt(item.msg_seq) > BigInt(previousCount))
            : []
        const offset = req.cursor ? Number(req.cursor.slice('changes:'.length)) : 0
        const end = offset + req.limit
        result.items = changes.slice(offset, end)
        result.has_more = end < changes.length
        result.next_cursor = result.has_more ? `changes:${end}` : ''
        result.sync_token = result.has_more ? '' : 'b1000'
      }
      return result
    })
    await chat.sync(false)
    expect(chat.messages[0]?.msg_seq).toBe('901')
    expect(chat.history.cursor).toBe('901')
    expect(chat.history.more).toBe(true)
    expect(chat.history.gap).toBe(true)
    request.mockClear()
    await chat.older()
    const query = request.mock.calls.find(([endpoint]) => endpoint === 'api/history/list')?.[1]
    expect(query).toMatchObject({ seq: '901', direction: 'backward', cursor: '' })
    expect(chat.messages[0]?.msg_seq).toBe('851')
  },
)

it('keeps recall metadata through history loading into the displayed timeline', async () => {
  const { server } = await setupMessages()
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
  await chat.loadHistory(true)
  const recalled = chat.messages.find((row) => row.msg_seq === '7')!
  expect(recalled.srv_ts).toBe(message('7').srv_ts)
  expect(recalled.status).toBe(1)
  expect(recalled.body).toBe('')
})

it('reads older confirmed messages locally after the initialized service goes offline', async () => {
  const { server, sync, request, repository } = await setupMessages()
  server.rows = Array.from({ length: 201 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  await sync.history('90', 2, { seq: '152', direction: 'backward', limit: 100 })
  await sync.history('90', 2, { seq: '52', direction: 'backward', limit: 100 })
  expect(await repository.holes('90')).toEqual([])
  chat.clearMessages()
  await chat.loadHistory(true)
  const first = chat.messages[0]!.msg_seq
  request.mockClear()
  request.mockRejectedValue(new Error('network offline'))
  await chat.older()
  expect(BigInt(chat.messages[0]!.msg_seq)).toBeLessThan(BigInt(first))
  expect(request).not.toHaveBeenCalled()
})
it('opens sparse history and uses authoritative queries after edit notifications', async () => {
  const { server, request } = await setupMessages()
  await chat.loadHistory(true)
  expect(chat.messages.map((m) => m.msg_seq)).toEqual(['7', '9'])
  const changed = { ...message('7', 'edited'), change_seq: '20' }
  server.rows = [changed, message('9')]
  server.event = 2
  chat.receive({ ...changed, body: 'untrusted websocket body' })
  expect(chat.messages[0]!.body).not.toBe('untrusted websocket body')
  await vi.waitFor(() => expect(chat.messages[0]!.body).toBe(changed.body))
  expect(request.mock.calls.some(([endpoint]) => endpoint === 'api/history/sync')).toBe(true)
})
it('discards a response from before clearing the current window', async () => {
  const { server, request } = await setupMessages()
  await chat.loadHistory(true)
  let finish!: (value: any) => void
  request.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finish = resolve
      }) as never,
  )
  const syncing = chat.sync(false)
  await vi.waitFor(() => expect(finish).toBeTypeOf('function'))
  chat.clearMessages()
  finish(await server.call('api/history/sync'))
  await syncing
  expect(chat.messages).toEqual([])
  expect(chat.history.more).toBe(false)
})
it('isolates old conversation failures and keeps the new window', async () => {
  const { server, request } = await setupMessages()
  await chat.loadHistory(true)
  let reject!: (value: Error) => void
  request.mockImplementationOnce(
    () =>
      new Promise((_resolve, fail) => {
        reject = fail
      }) as never,
  )
  const syncing = chat.sync(false)
  await vi.waitFor(() => expect(reject).toBeTypeOf('function'))
  server.rows.push({ ...message('7'), conv_id: '91' })
  const selecting = chat.select(conversation('91'))
  reject(new ApiError(2703, 'old membership revoked'))
  await Promise.all([syncing, selecting])
  expect(chat.selected?.conversation.conv_id).toBe('91')
  expect(chat.messages[0]?.conv_id).toBe('91')
})
it('keeps the new loading state when an older request finishes', async () => {
  const { server, request } = await setupMessages()
  server.rows = Array.from({ length: 101 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  let old!: (value: any) => void, newer!: (value: any) => void
  request
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          old = resolve
        }) as never,
    )
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          newer = resolve
        }) as never,
    )
  const older = chat.older()
  await vi.waitFor(() => expect(old).toBeTypeOf('function'))
  const selecting = chat.select(conversation('91'))
  await vi.waitFor(() => expect(newer).toBeTypeOf('function'))
  old(await server.call('api/history/list', { conv_id: '90' }))
  await older
  expect(chat.history.loading).toBe(true)
  newer(await server.call('api/history/list', { conv_id: '91' }))
  await selecting
  expect(chat.history.loading).toBe(false)
})
it('preserves list failures when the selected conversation changes', async () => {
  const { server } = await setupMessages()
  let fail!: (error: Error) => void
  vi.spyOn(chat, 'loadSocial').mockImplementation(
    () =>
      new Promise((_resolve, reject) => {
        fail = reject
      }),
  )
  const syncing = chat.sync()
  server.rows.push({ ...message('7'), conv_id: '91' })
  await chat.select(conversation('91'))
  fail(new Error('list synchronization failed'))
  await syncing
  expect(chat.error).toBe('list synchronization failed')
  expect(chat.messages[0]?.conv_id).toBe('91')
})
it('clears loading flags on account reset and stops old writers', async () => {
  const { sync } = await setupMessages()
  chat.loading = chat.history.loading = chat.history.more = true
  chat.reset()
  expect(chat.loading || chat.history.loading || chat.history.more).toBe(false)
  await expect(sync.request('90', 2)).rejects.toThrow('已停止')
})
it('accepts null list pages while initializing an empty account', async () => {
  await setupMessages(new MessageServer())
  vi.spyOn(api, 'call').mockImplementation(async (endpoint, params) => {
    if (endpoint === 'api/user/detail') return { uid: '42', nickname: 'New user' } as never
    if (endpoint === 'api/conversation/list' && 'limit' in (params || {}))
      return { items: null, next_cursor: '0:0', latest_cursor: '0:0', has_more: false } as never
    return { items: null, groups: null, has_more: false, server_epoch: 'test' } as never
  })
  await chat.start()
  expect(chat.error).toBe('')
  expect(chat.profile?.nickname).toBe('New user')
  expect(chat.conversations).toEqual([])
})

it('reconfirms the browsing window before publishing a coarse invalidation', async () => {
  const { server, request, sync } = await setupMessages()
  server.rows = Array.from({ length: 650 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  for (let seq = 601; seq > 1; seq -= 100)
    await sync.history('90', 2, { seq: String(seq), direction: 'backward', limit: 100 })
  await chat.loadHistory(true)
  chat.history.setFollowing(false)
  server.rows = server.rows.filter((row) => row.msg_seq !== '625')
  server.event = 651
  let invalidated = false
  request.mockImplementation(async (endpoint, req) => {
    const page = await server.call(endpoint, req)
    if (endpoint === 'api/history/sync') {
      page.items = []
      if (!invalidated) {
        page.invalidated_range = { lower_seq: '1', upper_seq: '650' }
        invalidated = true
      }
    }
    return page
  })
  await chat.sync(false)
  expect(chat.messages.some((row) => row.msg_seq === '650')).toBe(true)
  expect(chat.messages.some((row) => row.msg_seq === '625')).toBe(false)
  for (let n = 0; n < 10; n++) await chat.sync(false)
  expect(chat.history.following).toBe(false)
  expect(chat.messages.some((row) => row.msg_seq === '650')).toBe(true)
})

it('keeps the current slice when older pagination starts during invalidation', async () => {
  const { server, repository } = await setupMessages()
  server.rows = Array.from({ length: 650 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  const state = (await repository.state('90'))!
  await repository.apply('90', state.requestGeneration, server.position, [], {
    invalidated: { lower_seq: '1', upper_seq: '650' },
  })
  await chat.older()
  expect(chat.messages.at(-1)?.msg_seq).toBe('650')
  expect(BigInt(chat.messages[0]!.msg_seq)).toBeLessThan(601n)
  expect(chat.history.following).toBe(false)
  for (let n = 0; n < 5; n++) await chat.sync(false)
  expect(chat.messages.at(-1)?.msg_seq).toBe('650')
})

it('rebuilds invalidated coverage when paging while a checkpoint reset is pending', async () => {
  const { server, repository, sync } = await setupMessages()
  server.rows = Array.from({ length: 100 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  await sync.history('90', 2, { seq: '51', direction: 'backward', limit: 50 })
  expect(await repository.holes('90')).toEqual([])
  await repository.reset('90')
  await chat.older()
  expect(chat.messages.at(-1)?.msg_seq).toBe('100')
  expect(chat.messages[0]?.msg_seq).toBe('1')
})

it('publishes a confirmed empty window after all visible messages are deleted', async () => {
  const { server, repository, request } = await setupMessages()
  server.rows = Array.from({ length: 50 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  const state = (await repository.state('90'))!
  await repository.apply('90', state.requestGeneration, server.position, [], {
    invalidated: { lower_seq: '1', upper_seq: '50' },
  })
  request.mockImplementation(async (endpoint, req) => {
    const page = await server.call(endpoint, req)
    if (endpoint === 'api/history/list') {
      page.items = []
      page.has_more = false
      page.next_cursor = ''
      page.covered_range = { lower_seq: '1', upper_seq: '50' }
    }
    return page
  })
  await chat.older()
  expect(chat.messages).toEqual([])
  expect(chat.history.more).toBe(false)
})

it('retains the window when invalidation commits between confirmation and its local read', async () => {
  const { server, repository } = await setupMessages()
  server.rows = Array.from({ length: 100 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  const read = repository.historyPage.bind(repository)
  let invalidated = false
  vi.spyOn(repository, 'historyPage').mockImplementation(async (...args) => {
    if (!invalidated && args[1] === '101' && args[2] === 100) {
      invalidated = true
      const state = (await repository.state('90'))!
      await repository.apply('90', state.requestGeneration, server.position, [], {
        invalidated: { lower_seq: '1', upper_seq: '100' },
      })
    }
    return read(...args)
  })
  await chat.older()
  expect(invalidated).toBe(true)
  expect(chat.messages.map((row) => row.msg_seq)).toEqual(
    Array.from({ length: 50 }, (_, i) => String(i + 51)),
  )
  expect(chat.history.cursor).toBe('51')
  await chat.older()
  expect(chat.messages).toHaveLength(100)
  expect(chat.messages[0]?.msg_seq).toBe('1')
  expect(chat.messages.at(-1)?.msg_seq).toBe('100')
})

it('keeps an oversized browsing window while bounded calibration finishes', async () => {
  const { server, request, sync, repository } = await setupMessages()
  server.rows = Array.from({ length: 650 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  for (let seq = 601; seq > 1; seq -= 100)
    await sync.history('90', 2, { seq: String(seq), direction: 'backward', limit: 100 })
  while (chat.history.more) await chat.older()
  expect(chat.messages).toHaveLength(650)
  chat.history.setFollowing(false)
  server.rows = server.rows.filter((row) => row.msg_seq !== '625')
  server.event = 651
  let invalidated = false
  let historyRequests = 0
  request.mockImplementation(async (endpoint, req) => {
    if (endpoint === 'api/history/list') historyRequests++
    const page = await server.call(endpoint, req)
    if (endpoint === 'api/history/sync') {
      page.items = []
      if (!invalidated) {
        page.invalidated_range = { lower_seq: '1', upper_seq: '650' }
        invalidated = true
      }
    }
    return page
  })
  await chat.sync(false)
  expect(historyRequests).toBeLessThanOrEqual(4)
  expect(chat.messages.at(-1)?.msg_seq).toBe('650')
  for (let n = 0; n < 10; n++) {
    await chat.sync(false)
    expect(chat.messages.at(-1)?.msg_seq).toBe('650')
  }
  expect((await repository.state('90'))?.status).toBe('ready')
  expect(chat.messages.some((row) => row.msg_seq === '625')).toBe(false)
  expect(chat.history.following).toBe(false)
})

it('retains the entire window when an interior hole reopens after confirmation', async () => {
  const { server, repository } = await setupMessages()
  server.rows = Array.from({ length: 100 }, (_, index) => message(String(index + 1)))
  await chat.loadHistory(true)
  await chat.older()
  expect(chat.messages).toHaveLength(100)
  const read = repository.historyPage.bind(repository)
  let invalidated = false
  vi.spyOn(repository, 'historyPage').mockImplementation(async (...args) => {
    if (!invalidated && args[1] === '101' && args[2] === 150) {
      invalidated = true
      const state = (await repository.state('90'))!
      await repository.apply('90', state.requestGeneration, server.position, [], {
        invalidated: { lower_seq: '51', upper_seq: '75' },
      })
    }
    return read(...args)
  })
  await chat.older()
  expect(chat.messages).toHaveLength(100)
  for (let pass = 0; pass < 5; pass++) await chat.sync(false)
  expect(chat.messages).toHaveLength(100)
  expect(chat.messages[0]?.msg_seq).toBe('1')
})

it('keeps recall metadata outside physical window bounds when following new messages', async () => {
  const { server, sync, request, repository } = await setupMessages()
  server.rows = [message('1')]
  await sync.history('90', 2)
  const historySize = 2000
  server.rows = Array.from({ length: historySize }, (_, index) => message(String(index + 1)))
  server.rows[0] = { ...message('1'), status: pb_msg.MsgStatus.MSG_STATUS_REVOKED, body: '' }
  server.rows[historySize - 1] = {
    ...message(String(historySize)),
    msg_type: pb_msg.MsgType.MSG_TYPE_OPERATION_TIP,
    ref_seq: '1',
  }
  server.event++
  await chat.loadHistory(true)
  const page = await repository.historyPage('90', undefined, 50)
  expect(page.items[0]?.msg_seq).toBe('1')
  expect(page.range).toEqual({ lower: '1951', upper: '2000' })
  const newest = String(historySize + 1)
  server.rows.push(message(newest))
  server.event++
  request.mockImplementation(async (endpoint, req) => {
    const result = await server.call(endpoint, req)
    if (endpoint === 'api/history/sync') result.items = []
    return result
  })
  request.mockClear()
  await chat.sync(false)
  expect((await repository.messages('90')).at(-1)?.msg_seq).toBe(newest)
  expect(chat.messages.at(-1)?.msg_seq).toBe(newest)
  expect(request.mock.calls.filter(([endpoint]) => endpoint === 'api/history/list')).toHaveLength(1)
  expect(await repository.holes('90')).toEqual([{ lower: '2', upper: '1950' }])
})

it('retains a window if the latest fallback fragment becomes unknown before its local read', async () => {
  const { server, request, repository, sync } = await setupMessages()
  server.rows = Array.from({ length: 200 }, (_, i) => message(String(i + 1)))
  await chat.loadHistory(true)
  const original = chat.messages.map((row) => row.msg_seq)
  const originalCursor = chat.history.cursor
  server.rows = Array.from({ length: 2000 }, (_, i) => message(String(i + 1)))
  server.event = 2000
  request.mockImplementation(async (endpoint, req: any) => {
    const result = await server.call(endpoint, req)
    if (endpoint === 'api/history/sync') {
      const changes =
        req.sync_token === 'b1'
          ? result.items.filter((item: any) => BigInt(item.msg_seq) > 200n)
          : []
      const offset = req.cursor ? Number(req.cursor.slice('changes:'.length)) : 0,
        end = offset + req.limit
      result.items = changes.slice(offset, end)
      result.has_more = end < changes.length
      result.next_cursor = result.has_more ? `changes:${end}` : ''
      result.sync_token = result.has_more ? '' : 'b2000'
    }
    return result
  })
  let tailResult: boolean | undefined
  const tail = sync.tail.bind(sync)
  vi.spyOn(sync, 'tail').mockImplementation(async (...args) => (tailResult = await tail(...args)))
  const read = repository.historyPage.bind(repository)
  let invalidated = false
  vi.spyOn(repository, 'historyPage').mockImplementation(async (...args) => {
    if (!invalidated && tailResult === false && args[1] === undefined && args[2] === 100) {
      invalidated = true
      const state = (await repository.state('90'))!
      await repository.apply('90', state.requestGeneration, server.position, [], {
        invalidated: { lower_seq: '1', upper_seq: '2000' },
      })
    }
    return read(...args)
  })
  await chat.sync(false)
  expect(tailResult).toBe(false)
  expect(invalidated).toBe(true)
  expect(chat.messages.map((row) => row.msg_seq)).toEqual(original)
  expect(chat.history.cursor).toBe(originalCursor)
})

it('initializes latest history after its cached fragment becomes unknown', async () => {
  const { repository, request } = await setupMessages()
  await chat.loadHistory(true)
  const expected = chat.messages.map((row) => row.msg_seq)
  await repository.reset('90')
  expect((await repository.historyPage('90')).confirmed).toBe(false)
  request.mockClear()
  await chat.loadHistory(true)
  expect(request.mock.calls.some(([endpoint]) => endpoint === 'api/history/list')).toBe(true)
  expect(chat.messages.map((row) => row.msg_seq)).toEqual(expected)
})

it('publishes the latest window with bounded work after a thousand push notifications', async () => {
  const { server, request, repository } = await setupMessages()
  await chat.loadHistory(true)
  request.mockClear()
  server.rows = Array.from({ length: 1000 }, (_, i) => message(String(i + 10)))
  server.event = 1000
  for (const row of server.rows) chat.receive(row)
  await vi.waitFor(() => expect(chat.messages.at(-1)?.msg_seq).toBe('1009'), { timeout: 10000 })
  await vi.waitFor(() => expect((chat as any).messageNotifications.size).toBe(0))
  expect(
    request.mock.calls.filter(([endpoint]) => endpoint === 'api/history/sync').length,
  ).toBeLessThanOrEqual(3)
  expect(
    request.mock.calls.filter(([endpoint]) => endpoint === 'api/history/list').length,
  ).toBeLessThanOrEqual(10)
  const snapshot = await repository.auditSnapshot('90', 2000)
  expect(snapshot.records.filter((row) => row.message && BigInt(row.seq) >= 10n)).toHaveLength(1000)
  expect(
    snapshot.holes.every((hole) => BigInt(hole.upper) < BigInt(chat.history.range!.lower)),
  ).toBe(true)
  expect(chat.history.gap).toBe(true)
  expect(chat.error).toBe('')
})

it('checks notifications received during a window refresh before completing the merged work', async () => {
  const { server, request, outgoing } = await setupMessages()
  await chat.loadHistory(true)
  const recovery = vi.spyOn(outgoing, 'resume')
  let release!: () => void
  const gate = new Promise<void>((resolve) => {
    release = resolve
  })
  let started = false
  request.mockImplementation(async (endpoint, req) => {
    const page = await server.call(endpoint, req)
    if (endpoint === 'api/history/sync' && !started) {
      started = true
      await gate
    }
    return page
  })
  server.rows.push(message('10'))
  chat.receive(server.rows.at(-1)!)
  await vi.waitFor(() => expect(started).toBe(true))
  server.rows.push(message('11', 'later notification'))
  server.event++
  chat.receive(server.rows.at(-1)!)
  release()
  await vi.waitFor(() => expect((chat as any).messageNotifications.size).toBe(0))
  expect(chat.messages.at(-1)?.body).toContain('later notification')
  expect(recovery).toHaveBeenCalledTimes(2)
})
