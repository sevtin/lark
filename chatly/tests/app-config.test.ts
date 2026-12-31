// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { ApiClient } from '../src/api/client'
import { loadAppConfig, resourceUrl } from '../src/api/app-config'

const entry = 'https://entry.test/service'
const config = { api_url: 'https://api.test/v1', resource_url: 'https://cdn.test/files' }
const response = (data: unknown) => new Response(JSON.stringify({ code: 0, msg: 'success', data }))
afterEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

it('waits for a first configuration, then routes API and media separately', async () => {
  const client = new ApiClient(entry)
  let finish!: (r: Response) => void
  const fetcher = vi
    .fn()
    .mockReturnValueOnce(
      new Promise<Response>((resolve) => {
        finish = resolve
      }),
    )
    .mockResolvedValueOnce(response({}))
  vi.stubGlobal('fetch', fetcher)
  const ready = vi.fn()
  const starting = loadAppConfig(client).then(ready)
  await Promise.resolve()
  expect(ready).not.toHaveBeenCalled()
  expect(fetcher.mock.calls[0]![0].href).toBe(entry + '/open/user/app_config')
  expect(fetcher.mock.calls[0]![1]).toMatchObject({ method: 'GET', headers: {}, cache: 'no-store' })
  finish(response({ ...config, resource_url: config.resource_url + '/', future: { flag: true } }))
  await starting
  expect(JSON.parse(localStorage.getItem(localStorage.key(0)!)!)).toEqual({
    ...config,
    future: { flag: true },
  })
  expect(resourceUrl('photo.jpg')).toBe('https://cdn.test/files/photo.jpg')
  for (const id of [
    '..',
    '../outside',
    '//other.test/img',
    'javascript:alert(1)',
    'https://other.test/file',
  ])
    expect(resourceUrl(id)).toBeUndefined()
  await client.call('open/user/send_code')
  expect(fetcher.mock.calls[1]![0].href).toBe('https://api.test/v1/open/user/send_code')
})

it('opens immediately on a warm start and refreshes through the fixed entry', async () => {
  let finish!: (r: Response) => void
  const fetcher = vi
    .fn()
    .mockResolvedValueOnce(response(config))
    .mockReturnValueOnce(
      new Promise<Response>((resolve) => {
        finish = resolve
      }),
    )
  vi.stubGlobal('fetch', fetcher)
  await loadAppConfig(new ApiClient(entry))
  const client = new ApiClient(entry)
  await loadAppConfig(client)
  expect(client.base).toBe(config.api_url)
  expect(fetcher.mock.calls[1]![0].href).toBe(entry + '/open/user/app_config')
  finish(response({ api_url: 'https://new.test', resource_url: 'https://new.test/assets' }))
  await vi.waitFor(() => expect(client.base).toBe('https://new.test'))
  expect(resourceUrl('id.png')).toBe('https://new.test/assets/id.png')
  expect(fetcher).toHaveBeenCalledTimes(2)
})

it('keeps a valid cache when the refresh fails and rejects invalid cold responses', async () => {
  const client = new ApiClient(entry)
  const fetcher = vi
    .fn()
    .mockResolvedValueOnce(response(config))
    .mockRejectedValueOnce(new Error('offline'))
    .mockResolvedValueOnce(response({ ...config, resource_url: 'javascript:invalid' }))
  vi.stubGlobal('fetch', fetcher)
  await loadAppConfig(client)
  await loadAppConfig(client)
  expect(client.base).toBe(config.api_url)
  expect(resourceUrl('id.png')).toBe(config.resource_url + '/id.png')
  const other = new ApiClient('https://second.test')
  await expect(loadAppConfig(other)).rejects.toThrow()
  expect(other.base).toBe(other.bootstrap)
})

it('recovers startup reads when cached API fails before the new address arrives', async () => {
  const client = new ApiClient(entry)
  client.sessions.write({
    uid: '10',
    session_id: '20',
    access_token: 'token',
    access_expires_ts: Date.now() + 60000,
    refresh_token: 'refresh',
    refresh_expires_ts: Date.now() + 120000,
  })
  localStorage.setItem('chatly.app_config:' + entry + '/', JSON.stringify(config))
  let finish!: (r: Response) => void
  const pending = new Promise<Response>((resolve) => {
    finish = resolve
  })
  const calls: string[] = []
  vi.stubGlobal('fetch', async (url: URL) => {
    calls.push(url.href)
    if (url.origin === 'https://entry.test') return pending
    if (url.origin === 'https://api.test') throw new TypeError('offline')
    return response({ uid: '10' })
  })
  await loadAppConfig(client)
  const reads = ['api/user/detail', 'api/conversation/list', 'api/user/issue_ws_token'] as const
  const results = Promise.all(reads.map((path) => client.call(path)))
  await Promise.resolve()
  expect(calls).toContain(config.api_url + '/api/user/detail')
  finish(response({ ...config, api_url: 'https://fresh.test' }))
  await expect(results).resolves.toHaveLength(3)
  expect(calls.slice(-3).sort()).toEqual(reads.map((path) => 'https://fresh.test/' + path).sort())
})
