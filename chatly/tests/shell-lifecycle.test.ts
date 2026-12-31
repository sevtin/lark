// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { NMessageProvider } from 'naive-ui'
import Shell from '../src/views/Shell.vue'
import { chat } from '../src/stores/chat'
import { api } from '../src/api/client'
const transport = vi.hoisted(() => ({
  start: vi.fn(),
  stop: vi.fn(),
  kick: undefined as undefined | (() => void),
}))
vi.mock('../src/api/connection', () => ({
  ChatConnection: class {
    state = { status: 'online' }
    constructor(_receive: unknown, _reconnect: unknown, kick: () => void) {
      transport.kick = kick
    }
    start = transport.start
    stop = transport.stop
  },
}))
const cleanups: (() => void)[] = []
beforeEach(() => {
  transport.start.mockClear()
  transport.stop.mockClear()
})
afterEach(() => {
  cleanups.splice(0).forEach((cleanup) => cleanup())
  chat.reset()
  vi.restoreAllMocks()
})

it.each(['kick', 'navigation'] as const)(
  'releases resources once when bootstrap is interrupted by %s',
  async (reason) => {
    let finish!: () => void
    const pending = new Promise<void>((resolve) => {
      finish = resolve
    })
    chat.profile = null
    chat.loading = false
    vi.spyOn(chat, 'start').mockReturnValue(pending)
    const intervals = vi.spyOn(globalThis, 'setInterval').mockReturnValue(123 as never)
    const clear = vi.spyOn(globalThis, 'clearInterval')
    const listen = vi.spyOn(window, 'addEventListener')
    const remove = vi.spyOn(window, 'removeEventListener')
    const documentListen = vi.spyOn(document, 'addEventListener')
    const documentRemove = vi.spyOn(document, 'removeEventListener')
    const host = document.createElement('div')
    document.body.append(host)
    const app = createApp({ render: () => h(NMessageProvider, null, { default: () => h(Shell) }) })
    let mounted = true
    const unmount = () => {
      if (mounted) {
        app.unmount()
        mounted = false
      }
    }
    cleanups.push(() => {
      unmount()
      host.remove()
    })
    vi.spyOn(api, 'expire').mockImplementation(unmount)
    app.mount(host)
    await nextTick()
    expect(transport.start).toHaveBeenCalledTimes(1)
    expect(intervals.mock.calls.filter(([, delay]) => delay === 5000)).toHaveLength(1)
    if (reason === 'kick') transport.kick!()
    else unmount()
    expect(transport.stop).toHaveBeenCalledTimes(1)
    expect(clear).toHaveBeenCalledWith(123)
    const registered = listen.mock.calls.filter(([type]) => type === 'online' || type === 'keydown')
    const registeredVisibility = documentListen.mock.calls.filter(
      ([type]) => type === 'visibilitychange',
    )
    for (const [type, callback] of registered) expect(remove).toHaveBeenCalledWith(type, callback)
    for (const [type, callback] of registeredVisibility)
      expect(documentRemove).toHaveBeenCalledWith(type, callback)
    const timers = intervals.mock.calls.length
    const listeners = listen.mock.calls.length
    const visibility = documentListen.mock.calls.length
    finish()
    await pending
    await nextTick()
    expect(intervals).toHaveBeenCalledTimes(timers)
    expect(listen).toHaveBeenCalledTimes(listeners)
    expect(documentListen).toHaveBeenCalledTimes(visibility)
    expect(transport.start).toHaveBeenCalledTimes(1)
  },
)

it('keeps one set of resources after normal bootstrap and cleans it on unmount', async () => {
  let finish!: () => void
  const pending = new Promise<void>((resolve) => {
    finish = resolve
  })
  chat.profile = null
  chat.loading = false
  vi.spyOn(chat, 'start').mockReturnValue(pending)
  const intervals = vi.spyOn(globalThis, 'setInterval').mockReturnValue(456 as never)
  const clear = vi.spyOn(globalThis, 'clearInterval')
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({ render: () => h(NMessageProvider, null, { default: () => h(Shell) }) })
  app.mount(host)
  finish()
  await pending
  await nextTick()
  expect(intervals.mock.calls.filter(([, delay]) => delay === 5000)).toHaveLength(1)
  expect(transport.start).toHaveBeenCalledTimes(1)
  app.unmount()
  host.remove()
  expect(transport.stop).toHaveBeenCalledTimes(1)
  expect(clear).toHaveBeenCalledWith(456)
})

it('cancels active recording when switching to a different conversation', async () => {
  const originalDevices = Object.getOwnPropertyDescriptor(navigator, 'mediaDevices')
  const stopTrack = vi.fn(),
    stopRecorder = vi.fn(),
    startRecorder = vi.fn()
  Object.defineProperty(navigator, 'mediaDevices', {
    configurable: true,
    value: { getUserMedia: async () => ({ getTracks: () => [{ stop: stopTrack }] }) },
  })
  class Recorder {
    state = 'inactive'
    onstop: (() => void) | null = null
    mimeType = 'audio/webm'
    start() {
      startRecorder()
      this.state = 'recording'
    }
    stop() {
      stopRecorder()
      this.state = 'inactive'
      queueMicrotask(() => this.onstop?.())
    }
  }
  vi.stubGlobal('MediaRecorder', Recorder)
  vi.spyOn(chat, 'start').mockResolvedValue()
  vi.spyOn(api, 'call').mockResolvedValue({} as never)
  chat.selected = { conversation: { conv_id: '90', conv_type: 1 }, settings: {} } as never
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({ render: () => h(NMessageProvider, null, { default: () => h(Shell) }) })
  try {
    app.mount(host)
    await nextTick()
    host.querySelector<HTMLButtonElement>('button[aria-label="录制语音"]')!.click()
    await vi.waitFor(() => expect(startRecorder).toHaveBeenCalledOnce())
    chat.selected = { conversation: { conv_id: '91', conv_type: 1 }, settings: {} } as never
    await nextTick()
    await vi.waitFor(() => expect(stopTrack).toHaveBeenCalledOnce())
    expect(stopRecorder).toHaveBeenCalledOnce()
    expect(api.call).not.toHaveBeenCalledWith('api/oss/upload_file', expect.anything())
  } finally {
    app.unmount()
    host.remove()
    if (originalDevices) Object.defineProperty(navigator, 'mediaDevices', originalDevices)
    else Reflect.deleteProperty(navigator, 'mediaDevices')
    vi.unstubAllGlobals()
  }
})
