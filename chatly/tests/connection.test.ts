import { beforeEach, afterEach, describe, it, expect, vi } from 'vitest'
import { ChatConnection } from '../src/api/connection'
import { api } from '../src/api/client'
import * as downstream from '../src/api/downstream'
class Socket {
  static CONNECTING = 0
  static OPEN = 1
  static instances: Socket[] = []
  readyState = 0
  onopen: (() => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null
  sent: string[] = []
  constructor(public url: URL) {
    Socket.instances.push(this)
  }
  open() {
    this.readyState = 1
    this.onopen?.()
  }
  send(value: string) {
    this.sent.push(value)
    if (value === 'PING') this.onmessage?.({ data: 'PONG' })
  }
  close() {
    this.readyState = 3
    this.onclose?.()
  }
}
const grant = () => ({
  token: 'encrypted-ws-identity',
  expire: Math.floor(Date.now() / 1000) + 3600,
  uid: 42,
  platform: 5,
})
beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-12-10T04:00:00Z'))
  Socket.instances = []
  vi.stubGlobal('WebSocket', Socket)
  vi.stubGlobal('location', { href: 'http://localhost:5173/' })
  vi.spyOn(Math, 'random').mockReturnValue(0)
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})
describe('downstream connection', () => {
  it('renews before the returned expiry and sends only heartbeat frames', async () => {
    const request = vi.spyOn(api, 'call').mockImplementation(async () => grant() as never)
    const connection = new ChatConnection(vi.fn(), vi.fn(), vi.fn())
    connection.start()
    await vi.advanceTimersByTimeAsync(0)
    Socket.instances[0]!.open()
    await vi.advanceTimersByTimeAsync(3570000)
    expect(connection.state.status).toBe('reconnecting')
    await vi.advanceTimersByTimeAsync(1000)
    expect(request).toHaveBeenCalledTimes(2)
    expect(request).toHaveBeenCalledWith('api/user/issue_ws_token')
    expect(Socket.instances[0]!.sent.every((frame) => frame === 'PING' || frame === 'PONG')).toBe(
      true,
    )
    connection.stop()
  })
  it('does not reconnect after another Web session replaces it', async () => {
    const kicked = vi.fn(),
      receive = vi.fn()
    vi.spyOn(api, 'call').mockImplementation(async () => grant() as never)
    const connection = new ChatConnection(receive, vi.fn(), kicked)
    connection.start()
    await vi.advanceTimersByTimeAsync(0)
    Socket.instances[0]!.open()
    Socket.instances[0]!.onmessage?.({ data: '{"method":"KICK"}' })
    await vi.advanceTimersByTimeAsync(60000)
    expect(kicked).toHaveBeenCalledOnce()
    expect(Socket.instances).toHaveLength(1)
    expect(receive).not.toHaveBeenCalled()
    connection.stop()
  })
})

it('ignores a delayed close from a previous connection after restarting', async () => {
  vi.spyOn(api, 'call').mockImplementation(async () => grant() as never)
  const connection = new ChatConnection(vi.fn(), vi.fn(), vi.fn())
  connection.start()
  await vi.advanceTimersByTimeAsync(0)
  const old = Socket.instances[0]!
  old.open()
  const closed = old.onclose
  old.onclose = null
  connection.stop()
  connection.start()
  await vi.advanceTimersByTimeAsync(0)
  const current = Socket.instances[1]!
  current.open()
  closed?.()
  await vi.advanceTimersByTimeAsync(20000)
  expect(current.sent).toContain('PING')
  expect(connection.state.status).toBe('online')
  connection.stop()
})

it('retires closed sockets immediately, including events before the retry starts', async () => {
  const request = vi.spyOn(api, 'call').mockImplementation(async () => grant() as never)
  const kicked = vi.fn(),
    receive = vi.fn()
  const connection = new ChatConnection(receive, vi.fn(), kicked)
  connection.start()
  await vi.advanceTimersByTimeAsync(0)
  const old = Socket.instances[0]!
  old.open()
  old.close()
  old.onmessage?.({ data: '{"method":"KICK"}' })
  old.onmessage?.({ data: 'PING' })
  old.onopen?.()
  expect(connection.state.status).toBe('reconnecting')
  expect(kicked).not.toHaveBeenCalled()
  expect(receive).not.toHaveBeenCalled()
  expect(old.sent).not.toContain('PONG')
  await vi.advanceTimersByTimeAsync(1000)
  expect(request).toHaveBeenCalledTimes(2)
  Socket.instances[1]!.open()
  expect(connection.state.status).toBe('online')
  connection.stop()
})

it('does not conceal application callback errors as malformed frames', async () => {
  vi.spyOn(api, 'call').mockImplementation(async () => grant() as never)
  const receive = vi.fn(() => {
    throw new Error('callback failed')
  })
  const connection = new ChatConnection(receive, vi.fn(), vi.fn())
  connection.start()
  await vi.advanceTimersByTimeAsync(0)
  const socket = Socket.instances[0]!
  socket.open()
  vi.spyOn(downstream, 'decodeDownstream').mockReturnValue({
    kind: 'message',
    message: { conv_id: '90' } as never,
  })
  expect(() => socket.onmessage?.({ data: 'frame' })).toThrow('callback failed')
  expect(receive).toHaveBeenCalledOnce()
  connection.stop()
})
