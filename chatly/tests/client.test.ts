import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { ApiClient, decode, encode } from '../src/api/client'
const session = {
  access_token: 'old-access',
  refresh_token: 'refresh',
  access_expires_ts: Date.now() + 600000,
  refresh_expires_ts: Date.now() + 3600000,
  uid: '9007199254740993',
  session_id: '9007199254740995',
}
let values: Map<string, string>
beforeEach(() => {
  values = new Map()
  vi.stubGlobal('sessionStorage', {
    getItem: (key: string) => values.get(key) || null,
    setItem: (key: string, value: string) => values.set(key, value),
    removeItem: (key: string) => values.delete(key),
  })
  vi.stubGlobal('location', { origin: 'http://localhost:5173' })
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})
const response = (data: unknown, code = 0) =>
  new Response(JSON.stringify({ code, msg: code ? 'rejected' : 'success', data }))
describe('protocol precision', () => {
  it('decodes UTF-8 message bytes in history, previews and nested operation results', () => {
    const wireBody = (value: string) =>
      btoa(String.fromCharCode(...new TextEncoder().encode(value)))
    const body = JSON.stringify({ content: '消息 🌊' })
    const message = { conv_id: '9', msg_type: 1, body: wireBody(body) }
    const tip = { operation: 3, message }
    const result = decode(
      JSON.stringify({
        items: [message],
        last: message,
        notice: { conv_id: '9', msg_type: 11, body: wireBody(JSON.stringify(tip)) },
      }),
    ) as any
    expect(result.items[0].body).toBe(body)
    expect(result.last.body).toBe(body)
    expect(JSON.parse(result.notice.body).message.body).toBe(body)
    expect(decode('{"conv_id":"9","msg_type":1,"body":null}')).toMatchObject({ body: '' })
    expect(() => decode('{"conv_id":"9","msg_type":1,"body":"%%%"}')).toThrow()
    expect(() => decode('{"conv_id":"9","msg_type":1,"body":"/w=="}')).toThrow()
  })
  it('decodes unsafe integers without losing digits', () => {
    expect(decode('{"id":18446744073709551615,"time":1780000000000}')).toEqual({
      id: '18446744073709551615',
      time: 1780000000000,
    })
  })
  it('preserves numeric and null failed member UID lists from the group task response', async () => {
    const client = new ApiClient('')
    client.sessions.write(session)
    const fetcher = vi
      .fn()
      .mockResolvedValueOnce(
        new Response(
          '{"code":0,"msg":"success","data":{"failed_member_uids":[42,9007199254740993]}}',
        ),
      )
      .mockResolvedValueOnce(response({ failed_member_uids: null }))
    vi.stubGlobal('fetch', fetcher)
    const first = await client.call('api/group/member_task_status', { conv_id: '1' })
    const second = await client.call('api/group/member_task_status', { conv_id: '1' })
    expect(first.failed_member_uids).toEqual([42, '9007199254740993'])
    expect(second.failed_member_uids).toBeNull()
  })
  it('preserves string scalar IDs and numeric UID arrays', () => {
    expect(
      encode({
        conv_id: '9007199254740993',
        member_uids: ['9007199254740995'],
        receiver_uids: ['9007199254740997'],
        notify_enabled: false,
        gender: 0,
        bio: '',
      }),
    ).toBe(
      '{"conv_id":"9007199254740993","member_uids":[9007199254740995],"receiver_uids":[9007199254740997],"notify_enabled":false,"gender":0,"bio":""}',
    )
  })
  it('rejects malformed and overflowing UID arrays', () => {
    expect(() => encode({ member_uids: ['1e3'] })).toThrow()
    expect(() => encode({ visible_uids: ['18446744073709551616'] })).toThrow()
  })
})
describe('API authentication', () => {
  it('serializes concurrent refreshes before authenticated requests', async () => {
    const client = new ApiClient('')
    client.sessions.write({ ...session, access_expires_ts: 0 })
    let refreshes = 0
    const fetcher = vi.fn(async (url: URL, options: RequestInit) => {
      if (url.pathname.endsWith('refresh_token')) {
        refreshes++
        await new Promise((resolve) => setTimeout(resolve, 10))
        return response({ ...session, access_token: 'new-access', refresh_token: 'new-refresh' })
      }
      expect((options.headers as Record<string, string>).Authorization).toBe('Bearer new-access')
      return response({})
    })
    vi.stubGlobal('fetch', fetcher)
    await Promise.all([client.call('api/user/detail'), client.call('api/user/config')])
    expect(refreshes).toBe(1)
  })
  it('does not restore a session when logout happens during refresh', async () => {
    const client = new ApiClient('')
    client.sessions.write(session)
    let resolve!: (value: Response) => void
    vi.stubGlobal(
      'fetch',
      vi.fn(() => new Promise<Response>((done) => (resolve = done))),
    )
    const refresh = client.refresh()
    client.expire()
    resolve(response({ ...session, access_token: 'rotated' }))
    await expect(refresh).rejects.toThrow()
    expect(client.sessions.read()).toBeNull()
  })
  it('sends GET query parameters and refuses missing authorization', async () => {
    const client = new ApiClient('')
    await expect(client.call('api/user/detail')).rejects.toThrow('请先登录')
    client.sessions.write(session)
    const fetcher = vi.fn(async (_url: URL, _options: RequestInit) => response({ items: [] }))
    vi.stubGlobal('fetch', fetcher)
    await client.call('api/history/list', { conv_type: 2, conv_id: '9007199254740993', seq: '0' })
    expect(String(fetcher.mock.calls[0]![0])).toContain('conv_id=9007199254740993')
  })
  it('posts conversation ID batches without integer precision loss', async () => {
    const client = new ApiClient('')
    client.sessions.write(session)
    const fetcher = vi.fn(async (_url: URL, _options: RequestInit) => response({ items: [] }))
    vi.stubGlobal('fetch', fetcher)
    await client.call('api/conversation/details', {
      conv_ids: ['9007199254740993'],
    })
    const options = fetcher.mock.calls[0]![1]
    expect(options.method).toBe('POST')
    expect(options.body).toBe('{"conv_ids":[9007199254740993]}')
  })
  it('logs out on a rejected refresh, but preserves the session on a network error', async () => {
    const client = new ApiClient('')
    client.sessions.write(session)
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => {
        throw new TypeError('offline')
      }),
    )
    await expect(client.refresh()).rejects.toThrow('offline')
    expect(client.sessions.read()).not.toBeNull()
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => response(null, 401)),
    )
    await expect(client.refresh()).rejects.toThrow('rejected')
    expect(client.sessions.read()).toBeNull()
  })
})

describe('session replacement races', () => {
  it.each([0, 401])(
    'keeps a new login when an old refresh completes with code %i',
    async (code) => {
      const client = new ApiClient('')
      client.sessions.write(session)
      const expired = vi.fn()
      client.onExpired = expired
      let finish!: (value: Response) => void
      vi.stubGlobal(
        'fetch',
        vi.fn(() => new Promise<Response>((resolve) => (finish = resolve))),
      )
      const refresh = client.refresh()
      const newer = { ...session, uid: '43', refresh_token: 'other-refresh' }
      client.sessions.write(newer)
      finish(response(session, code))
      await expect(refresh).rejects.toThrow()
      expect(client.sessions.read()).toEqual(newer)
      expect(expired).not.toHaveBeenCalled()
    },
  )
  it('never replays an old account request under a new login', async () => {
    const client = new ApiClient('')
    client.sessions.write(session)
    let finish!: (value: Response) => void
    const fetcher = vi
      .fn()
      .mockImplementationOnce(() => new Promise<Response>((resolve) => (finish = resolve)))
      .mockRejectedValue(new Error('unexpected cross-session retry'))
    vi.stubGlobal('fetch', fetcher)
    const pending = client.call('api/user/config')
    const newer = { ...session, uid: '43', refresh_token: 'other-refresh' }
    client.sessions.write(newer)
    finish(response(null, 401))
    await expect(pending).rejects.toThrow('会话已变更')
    expect(fetcher).toHaveBeenCalledOnce()
    expect(client.sessions.read()).toEqual(newer)
  })
  it('reuses the rotated token when an older access-token rejection arrives late', async () => {
    const client = new ApiClient('')
    client.sessions.write(session)
    let finish!: (value: Response) => void
    const fetcher = vi
      .fn()
      .mockImplementationOnce(() => new Promise<Response>((resolve) => (finish = resolve)))
      .mockImplementationOnce(async (_url: URL, options: RequestInit) => {
        expect((options.headers as Record<string, string>).Authorization).toBe('Bearer rotated')
        return response({})
      })
    vi.stubGlobal('fetch', fetcher)
    const pending = client.call('api/user/config')
    client.sessions.write({ ...session, access_token: 'rotated', refresh_token: 'rotated-refresh' })
    finish(response(null, 401))
    await pending
    expect(fetcher).toHaveBeenCalledTimes(2)
  })
})

it('refreshes a new login independently while an old refresh is still pending', async () => {
  const client = new ApiClient('')
  client.sessions.write(session)
  let finishOld!: (value: Response) => void
  const newer = { ...session, uid: '43', refresh_token: 'new-login' }
  const rotated = { ...newer, refresh_token: 'new-login-rotated' }
  const fetcher = vi
    .fn()
    .mockImplementationOnce(() => new Promise<Response>((resolve) => (finishOld = resolve)))
    .mockResolvedValueOnce(response(rotated))
  vi.stubGlobal('fetch', fetcher)
  const old = client.refresh()
  const oldRejected = expect(old).rejects.toThrow('会话已变更')
  client.sessions.write(newer)
  await expect(client.refresh()).resolves.toEqual(rotated)
  finishOld(response(session))
  await oldRejected
  expect(client.sessions.read()).toEqual(rotated)
  expect(fetcher).toHaveBeenCalledTimes(2)
})

it('does not retry across a login change after refresh has already succeeded', async () => {
  const client = new ApiClient('')
  client.sessions.write(session)
  const rotated = { ...session, access_token: 'rotated', refresh_token: 'rotated-refresh' }
  const newer = { ...session, uid: '43', session_id: '44', refresh_token: 'new-login' }
  const write = client.sessions.write.bind(client.sessions)
  vi.spyOn(client.sessions, 'write').mockImplementation((value) => {
    write(value)
    if (value.refresh_token === rotated.refresh_token) queueMicrotask(() => write(newer))
  })
  const fetcher = vi.fn(async (url: URL) => {
    if (url.pathname.endsWith('refresh_token')) return response(rotated)
    if (fetcher.mock.calls.length === 1) return response(null, 401)
    return response({})
  })
  vi.stubGlobal('fetch', fetcher)
  await expect(client.call('api/user/config')).rejects.toThrow('会话已变更')
  expect(fetcher).toHaveBeenCalledTimes(2)
  expect(client.sessions.read()).toEqual(newer)
})

it.each(['null', '[]', '{}', '{"code":"0","msg":"invalid"}', '{"code":0,"msg":null}'])(
  'rejects a malformed HTTP envelope: %s',
  async (body) => {
    const client = new ApiClient('')
    client.sessions.write(session)
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response(body)),
    )
    await expect(client.call('api/user/detail')).rejects.toThrow('服务响应无效')
    expect(client.sessions.read()?.uid).toBe(session.uid)
  },
)

it('refreshes after an HTTP 401 even when the gateway response is not JSON', async () => {
  const client = new ApiClient('')
  client.sessions.write(session)
  let requests = 0
  const fetcher = vi.fn(async (url: URL, options: RequestInit) => {
    if (url.pathname.endsWith('refresh_token'))
      return response({ ...session, access_token: 'renewed', refresh_token: 'renewed-refresh' })
    requests++
    if (requests === 1) return new Response('<html>unauthorized</html>', { status: 401 })
    expect((options.headers as Record<string, string>).Authorization).toBe('Bearer renewed')
    return response({ uid: session.uid })
  })
  vi.stubGlobal('fetch', fetcher)
  expect(await client.call('api/user/detail')).toEqual({ uid: session.uid })
  expect(fetcher).toHaveBeenCalledTimes(3)
})

it('does not send an expired-token request after login changes while proactive refresh resumes', async () => {
  const client = new ApiClient('')
  client.sessions.write({ ...session, access_expires_ts: 0 })
  const rotated = { ...session, access_token: 'rotated', refresh_token: 'rotated-refresh' }
  const newer = { ...session, uid: '43', session_id: '44', refresh_token: 'new-login' }
  const write = client.sessions.write.bind(client.sessions)
  vi.spyOn(client.sessions, 'write').mockImplementation((value) => {
    write(value)
    if (value.refresh_token === rotated.refresh_token) queueMicrotask(() => write(newer))
  })
  const fetcher = vi.fn(async (url: URL) =>
    url.pathname.endsWith('refresh_token') ? response(rotated) : response({}),
  )
  vi.stubGlobal('fetch', fetcher)
  await expect(client.call('api/user/update', { bio: 'old account mutation' })).rejects.toThrow(
    '会话已变更',
  )
  expect(fetcher).toHaveBeenCalledTimes(1)
  expect(client.sessions.read()).toEqual(newer)
})

it('requires login without a refresh HTTP request when both tokens have expired', async () => {
  const client = new ApiClient('')
  client.sessions.write({ ...session, access_expires_ts: 0, refresh_expires_ts: Date.now() - 1 })
  const expired = vi.fn()
  client.onExpired = expired
  const fetcher = vi.fn(async () => response(null, 401))
  vi.stubGlobal('fetch', fetcher)
  await expect(client.call('api/user/detail')).rejects.toThrow('重新登录')
  expect(fetcher).not.toHaveBeenCalled()
  expect(expired).toHaveBeenCalledTimes(1)
  expect(client.sessions.read()).toBeNull()
})

it('merges a burst of 50 expired-token requests into one refresh', async () => {
  const client = new ApiClient('')
  client.sessions.write({ ...session, access_expires_ts: 0 })
  let finish!: (value: Response) => void
  const fetcher = vi.fn(async (url: URL, options: RequestInit) => {
    if (url.pathname.endsWith('refresh_token'))
      return new Promise<Response>((resolve) => (finish = resolve))
    expect((options.headers as Record<string, string>).Authorization).toBe('Bearer rotated')
    return response({})
  })
  vi.stubGlobal('fetch', fetcher)
  const pending = Array.from({ length: 50 }, () => client.call('api/user/config'))
  expect(fetcher).toHaveBeenCalledTimes(1)
  finish(response({ ...session, access_token: 'rotated', refresh_token: 'rotated-refresh' }))
  await Promise.all(pending)
  expect(fetcher.mock.calls.filter(([url]) => url.pathname.endsWith('refresh_token'))).toHaveLength(
    1,
  )
  expect(fetcher).toHaveBeenCalledTimes(51)
})

it('merges simultaneous 401 responses and retries each request once with the rotated token', async () => {
  const client = new ApiClient('')
  client.sessions.write(session)
  let refreshes = 0
  const fetcher = vi.fn(async (url: URL, options: RequestInit) => {
    if (url.pathname.endsWith('refresh_token')) {
      refreshes++
      return response({ ...session, access_token: 'rotated', refresh_token: 'rotated-refresh' })
    }
    return response(
      {},
      (options.headers as Record<string, string>).Authorization === 'Bearer old-access' ? 401 : 0,
    )
  })
  vi.stubGlobal('fetch', fetcher)
  await Promise.all(Array.from({ length: 50 }, () => client.call('api/user/config')))
  expect(refreshes).toBe(1)
  expect(fetcher).toHaveBeenCalledTimes(101)
})

it('releases all refresh waiters on timeout and allows a later retry', async () => {
  vi.useFakeTimers()
  try {
    const client = new ApiClient('')
    client.sessions.write({ ...session, access_expires_ts: 0 })
    // Drive the actual abort signal deterministically; no 20-second wall-clock wait.
    vi.spyOn(AbortSignal, 'timeout').mockImplementation((ms) => {
      const controller = new AbortController()
      setTimeout(() => controller.abort(new DOMException('Timed out', 'TimeoutError')), ms)
      return controller.signal
    })
    let refreshes = 0
    const fetcher = vi.fn(async (url: URL, options: RequestInit) => {
      if (url.pathname.endsWith('refresh_token')) {
        if (++refreshes === 1)
          return new Promise<Response>((_resolve, reject) => {
            options.signal!.addEventListener('abort', () => reject(options.signal!.reason), {
              once: true,
            })
          })
        return response({ ...session, access_token: 'rotated', refresh_token: 'rotated-refresh' })
      }
      return response({})
    })
    vi.stubGlobal('fetch', fetcher)
    const pending = Promise.allSettled(
      Array.from({ length: 50 }, () => client.call('api/user/config')),
    )
    await vi.advanceTimersByTimeAsync(20000)
    expect((await pending).every((result) => result.status === 'rejected')).toBe(true)
    expect(client.sessions.read()?.refresh_token).toBe(session.refresh_token)
    await client.call('api/user/config')
    expect(refreshes).toBe(2)
  } finally {
    vi.useRealTimers()
  }
})

it('uses a valid access token even if the refresh token has already expired', async () => {
  const client = new ApiClient('')
  client.sessions.write({ ...session, refresh_expires_ts: 0 })
  const fetcher = vi.fn(async () => response({ uid: session.uid }))
  vi.stubGlobal('fetch', fetcher)
  expect(await client.call('api/user/detail')).toEqual({ uid: session.uid })
  expect(fetcher).toHaveBeenCalledTimes(1)
  expect(client.sessions.read()).not.toBeNull()
})

it('rejects a shared refresh once without leaving any waiting requests locked', async () => {
  const client = new ApiClient('')
  client.sessions.write({ ...session, access_expires_ts: 0 })
  const expired = vi.fn()
  client.onExpired = expired
  const fetcher = vi.fn(async () => response(null, 401))
  vi.stubGlobal('fetch', fetcher)
  const results = await Promise.allSettled(
    Array.from({ length: 50 }, () => client.call('api/user/config')),
  )
  expect(results.every((result) => result.status === 'rejected')).toBe(true)
  expect(fetcher).toHaveBeenCalledTimes(1)
  expect(expired).toHaveBeenCalledTimes(1)
  client.sessions.write({
    ...session,
    access_token: 'new-login',
    refresh_token: 'new-login-refresh',
  })
  fetcher.mockResolvedValue(response({ uid: session.uid }))
  expect(await client.call('api/user/detail')).toEqual({ uid: session.uid })
})

it('preserves a permanent mute and a null preview when decoding a conversation', () => {
  const item = decode('{"settings":{"mute_until_ts":18446744073709551615},"last":null}')
  expect(item).toEqual({ settings: { mute_until_ts: '18446744073709551615' }, last: null })
})

describe('API address changes', () => {
  it.each([0, 401, 1404, 1702])('isolates an old refresh response with code %i', async (code) => {
    const client = new ApiClient('https://old.test')
    client.sessions.write(session)
    client.onExpired = vi.fn()
    let finish!: (r: Response) => void
    const renewed = { ...session, access_token: 'new-access', refresh_token: 'new-refresh' }
    const fetcher = vi
      .fn()
      .mockReturnValueOnce(
        new Promise<Response>((resolve) => {
          finish = resolve
        }),
      )
      .mockResolvedValueOnce(response(renewed))
    vi.stubGlobal('fetch', fetcher)
    const pending = client.refresh()
    client.base = 'https://new.test'
    finish(response({ ...session, access_token: 'obsolete' }, code))
    await expect(pending).rejects.toThrow()
    expect(client.sessions.read()).toEqual(session)
    expect(client.onExpired).not.toHaveBeenCalled()
    await expect(client.refresh()).resolves.toEqual(renewed)
    expect(fetcher.mock.calls[1]![0].origin).toBe(client.base)
  })
  it('does not replay a write or expire the login after an old 401', async () => {
    const client = new ApiClient('https://old.test')
    client.sessions.write(session)
    const fetcher = vi.fn().mockResolvedValue(response(null, 401))
    vi.stubGlobal('fetch', fetcher)
    const pending = client.call('api/conversation/pin', { conv_id: '7', conv_type: 1 })
    client.base = 'https://new.test'
    await expect(pending).rejects.toThrow('服务地址已变更')
    expect(fetcher).toHaveBeenCalledTimes(1)
    expect(client.sessions.read()).toEqual(session)
  })
  it('does not restart a read under a different login', async () => {
    const client = new ApiClient('https://old.test')
    client.sessions.write(session)
    const fetcher = vi.fn().mockResolvedValue(response({ uid: session.uid }))
    vi.stubGlobal('fetch', fetcher)
    const pending = client.call('api/user/detail')
    client.base = 'https://new.test'
    client.sessions.write({ ...session, session_id: '12' })
    await expect(pending).rejects.toThrow('会话已变更')
    expect(fetcher).toHaveBeenCalledTimes(1)
  })
})

it('waits for the configured address before rotating a single-use refresh token', async () => {
  const client = new ApiClient('https://old.test')
  client.sessions.write({ ...session, access_expires_ts: 0 })
  let finish!: () => void
  client.trackConfigRefresh(
    new Promise<void>((resolve) => {
      finish = resolve
    }),
  )
  const fetcher = vi.fn().mockResolvedValue(response(session))
  vi.stubGlobal('fetch', fetcher)
  const pending = Promise.all([client.refresh(), client.refresh()])
  expect(fetcher).not.toHaveBeenCalled()
  client.base = 'https://new.test'
  finish()
  await pending
  expect(fetcher).toHaveBeenCalledTimes(1)
  expect(fetcher.mock.calls[0]![0].href).toBe(client.base + '/open/user/refresh_token')
})

it('decodes nested merged items as ordinary Message snapshots', () => {
  const original = {
    conv_id: '9',
    srv_msg_id: '100',
    msg_seq: '3',
    msg_type: 1,
    sender_uid: '42',
    sender_name: 'Original sender',
    sender_avatar: 'avatar',
    srv_ts: 123456,
    body: btoa(JSON.stringify({ content: 'original text' })),
  }
  const envelope = {
    conv_id: '20',
    msg_type: 7,
    body: btoa(JSON.stringify({ title: 'records', items: [original] })),
  }
  const decoded = decode(JSON.stringify(envelope)) as { body: string }
  const merged = JSON.parse(decoded.body)
  expect(merged.items[0]).toMatchObject({
    sender_name: 'Original sender',
    sender_avatar: 'avatar',
    srv_ts: 123456,
  })
  expect(JSON.parse(merged.items[0].body)).toEqual({ content: 'original text' })
})
