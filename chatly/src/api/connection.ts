import { reactive } from 'vue'
import { api } from './client'
import { decodeDownstream } from './downstream'
import type { EventNotice } from './events'
import type { pb_msg } from './contracts'

const handshakeTimeoutMs = 15_000
const heartbeatIntervalMs = 20_000
const pongTimeoutMs = 65_000
const tokenRenewalLeadMs = 30_000
const minimumRenewalDelayMs = 1_000
const reconnectInitialDelayMs = 1_000
const reconnectMaximumDelayMs = 30_000
const reconnectMaximumExponent = 5
const reconnectJitterMs = 700
const millisecondsPerSecond = 1_000

/** Downstream-only WebSocket transport; all commands continue through HTTP. */
export class ChatConnection {
  state = reactive({
    status: 'idle' as 'idle' | 'connecting' | 'online' | 'reconnecting' | 'replaced',
  })
  private socket: WebSocket | null = null
  private timer: ReturnType<typeof setTimeout> | undefined
  private renewal: ReturnType<typeof setTimeout> | undefined
  private heartbeat: ReturnType<typeof setInterval> | undefined
  private stopped = true
  private attempt = 0
  private generation = 0
  private lastPong = 0
  constructor(
    private readonly receive: (message: pb_msg.Message) => void,
    private readonly reconnect: () => void,
    private readonly kicked: () => void,
    private readonly receiveEvent: (event: EventNotice) => void = () => {},
  ) {}
  start() {
    if (!this.stopped) return
    this.stopped = false
    void this.connect()
  }
  stop() {
    this.stopped = true
    this.attempt = 0
    ++this.generation
    clearTimeout(this.timer)
    clearTimeout(this.renewal)
    clearInterval(this.heartbeat)
    this.socket?.close()
    this.socket = null
    this.state.status = 'idle'
  }
  private async connect() {
    if (this.stopped) return
    const generation = ++this.generation
    this.state.status = this.attempt ? 'reconnecting' : 'connecting'
    try {
      const grant = await api.call('api/user/issue_ws_token')
      if (this.stopped || generation !== this.generation) return
      const url = new URL(import.meta.env.VITE_WS_URL || '/ws', location.href)
      if (url.protocol === 'https:') url.protocol = 'wss:'
      if (url.protocol === 'http:') url.protocol = 'ws:'
      url.searchParams.set('token', grant.token)
      const socket = new WebSocket(url)
      this.socket = socket
      const timeout = setTimeout(() => {
        if (socket.readyState === WebSocket.CONNECTING) socket.close()
      }, handshakeTimeoutMs)
      socket.onopen = () => {
        if (this.stopped || generation !== this.generation) {
          socket.close()
          return
        }
        clearTimeout(timeout)
        this.attempt = 0
        this.lastPong = Date.now()
        this.state.status = 'online'
        this.reconnect()
        clearTimeout(this.renewal)
        this.renewal = setTimeout(
          () => socket.close(),
          Math.max(
            minimumRenewalDelayMs,
            grant.expire * millisecondsPerSecond - Date.now() - tokenRenewalLeadMs,
          ),
        )
        clearInterval(this.heartbeat)
        this.heartbeat = setInterval(() => {
          if (Date.now() - this.lastPong > pongTimeoutMs) {
            socket.close()
            return
          }
          if (socket.readyState === WebSocket.OPEN) socket.send('PING')
        }, heartbeatIntervalMs)
      }
      socket.onmessage = (event) => {
        if (generation !== this.generation) return
        const frame = decodeDownstream(event.data)
        if (!frame) return
        switch (frame.kind) {
          case 'PING':
            socket.send('PONG')
            break
          case 'PONG':
            this.lastPong = Date.now()
            break
          case 'CLOSE':
            socket.close()
            break
          case 'KICK':
            this.stop()
            this.state.status = 'replaced'
            this.kicked()
            break
          case 'event':
            this.receiveEvent(frame.event)
            break
          case 'message':
            this.receive(frame.message)
            break
        }
      }
      socket.onclose = () => {
        clearTimeout(timeout)
        if (generation !== this.generation) return
        ++this.generation
        this.socket = null
        clearTimeout(this.renewal)
        clearInterval(this.heartbeat)
        if (!this.stopped) this.schedule()
      }
      socket.onerror = () => socket.close()
    } catch {
      if (generation === this.generation && !this.stopped) this.schedule()
    }
  }
  private schedule() {
    this.state.status = 'reconnecting'
    clearTimeout(this.timer)
    this.timer = setTimeout(
      () => void this.connect(),
      Math.min(
        reconnectMaximumDelayMs,
        reconnectInitialDelayMs * 2 ** Math.min(this.attempt++, reconnectMaximumExponent),
      ) +
        Math.random() * reconnectJitterMs,
    )
  }
}
