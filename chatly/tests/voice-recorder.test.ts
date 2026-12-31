// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { NMessageProvider } from 'naive-ui'
import VoiceRecorder from '../src/components/VoiceRecorder.vue'
let unmount: (() => void) | undefined
const originalDevices = Object.getOwnPropertyDescriptor(navigator, 'mediaDevices')
afterEach(() => {
  unmount?.()
  unmount = undefined
  if (originalDevices) Object.defineProperty(navigator, 'mediaDevices', originalDevices)
  else Reflect.deleteProperty(navigator, 'mediaDevices')
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})
function mountRecorder(getUserMedia: () => Promise<MediaStream>) {
  Object.defineProperty(navigator, 'mediaDevices', { configurable: true, value: { getUserMedia } })
  const created = vi.fn()
  class Recorder {
    state = 'inactive'
    constructor() {
      created()
    }
  }
  vi.stubGlobal('MediaRecorder', Recorder)
  const received = vi.fn()
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () =>
      h(NMessageProvider, null, { default: () => h(VoiceRecorder, { onRecorded: received }) }),
  })
  app.mount(host)
  unmount = () => app.unmount()
  return { host, created, received }
}
it('releases a microphone granted after the recorder has unmounted', async () => {
  let grant!: (value: MediaStream) => void
  const stop = vi.fn()
  const { host, created, received } = mountRecorder(
    () =>
      new Promise((resolve) => {
        grant = resolve
      }),
  )
  host.querySelector<HTMLButtonElement>('button[aria-label="录制语音"]')!.click()
  await nextTick()
  unmount!()
  unmount = undefined
  grant({ getTracks: () => [{ stop }] } as unknown as MediaStream)
  await vi.waitFor(() => expect(stop).toHaveBeenCalledOnce())
  expect(created).not.toHaveBeenCalled()
  expect(received).not.toHaveBeenCalled()
})
it('does not show a stale permission error after leaving the recorder', async () => {
  let reject!: (error: Error) => void
  const { host, created } = mountRecorder(
    () =>
      new Promise((_resolve, fail) => {
        reject = fail
      }),
  )
  host.querySelector<HTMLButtonElement>('button[aria-label="录制语音"]')!.click()
  await nextTick()
  unmount!()
  unmount = undefined
  reject(new Error('old permission denied'))
  await nextTick()
  expect(created).not.toHaveBeenCalled()
  expect(document.body.textContent).not.toContain('old permission denied')
})
