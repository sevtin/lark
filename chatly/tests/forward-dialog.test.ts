// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import ForwardDialog from '../src/components/ForwardDialog.vue'
import { chat } from '../src/stores/chat'
import type { Conversation, Message } from '../src/models/chat'
vi.hoisted(() => {
  class LayoutObserver {
    private targets = new Set<Element>()
    constructor(private callback: ResizeObserverCallback) {}
    observe(target: Element) {
      this.targets.add(target)
      queueMicrotask(() => {
        if (!this.targets.has(target)) return
        const height = target.classList.contains('virtual-collection-row') ? 56 : 360
        const size = [{ blockSize: height, inlineSize: 480 }]
        this.callback(
          [
            {
              target,
              contentRect: new DOMRect(0, 0, 480, height),
              borderBoxSize: size,
              contentBoxSize: size,
              devicePixelContentBoxSize: size,
            },
          ],
          this as unknown as ResizeObserver,
        )
      })
    }
    unobserve(target: Element) {
      this.targets.delete(target)
    }
    disconnect() {
      this.targets.clear()
    }
  }
  globalThis.ResizeObserver = LayoutObserver
  window.ResizeObserver = LayoutObserver
})
let cleanup = () => {}
afterEach(() => {
  cleanup()
  chat.reset()
  vi.restoreAllMocks()
})
async function flush() {
  await nextTick()
  await new Promise((resolve) => setTimeout(resolve, 40))
  await nextTick()
}
it('selects all 10000 private/group conversations while rendering only the viewport', async () => {
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(360)
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(360)
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(
    new DOMRect(0, 0, 480, 360),
  )
  chat.conversations = Array.from({ length: 10000 }, (_, i) => ({
    conversation: { conv_id: String(i + 1), conv_type: i % 2 ? 2 : 1 },
    settings: {},
    title: `target ${i}`,
    unread_count: 0,
  })) as Conversation[]
  const root = document.createElement('div')
  document.body.append(root)
  const app = createApp({
    render: () =>
      h(ForwardDialog, {
        messages: [{ conv_id: '1', conv_type: 1, msg_seq: '1', srv_msg_id: '1' } as Message],
      }),
  })
  app.mount(root)
  cleanup = () => {
    app.unmount()
    root.remove()
  }
  await flush()
  const rows = document.querySelectorAll('.forward-row')
  expect(rows.length).toBeGreaterThan(0)
  expect(rows.length).toBeLessThan(50)
  const search = [...document.querySelectorAll<HTMLInputElement>('input')].find(
    (input) => input.placeholder === '搜索单聊或群聊',
  )!
  search.value = 'no matching conversation'
  search.dispatchEvent(new Event('input', { bubbles: true }))
  await flush()
  const all = document.querySelector<HTMLElement>('.forward-selection .n-checkbox')!
  all.click()
  await flush()
  expect(document.querySelector('.forward-selection')?.textContent).toContain('10000 / 10000')
  expect(document.querySelectorAll('.forward-row')).toHaveLength(0)
  all.click()
  await flush()
  expect(document.querySelector('.forward-selection')?.textContent).toContain('0 / 10000')
})

it('submits multiple references with the selected merged mode', async () => {
  const { api } = await import('../src/api/client')
  const { pb_msg } = await import('../src/api/contracts')
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42', session_id: '1' } as never)
  const request = vi.spyOn(chat, 'batchForward').mockResolvedValue({ accepted: true } as never)
  chat.conversations = [
    { conversation: { conv_id: '20', conv_type: 2 }, settings: {}, title: 'target' },
  ] as Conversation[]
  const root = document.createElement('div')
  document.body.append(root)
  const app = createApp({
    render: () =>
      h(ForwardDialog, {
        messages: [
          { conv_id: '9', conv_type: 2, msg_seq: '1', srv_msg_id: '10' } as Message,
          { conv_id: '9', conv_type: 2, msg_seq: '2', srv_msg_id: '11' } as Message,
        ],
      }),
  })
  app.mount(root)
  cleanup = () => {
    app.unmount()
    root.remove()
  }
  await flush()
  expect(document.body.textContent).toContain('已选 2 条消息')
  const merged = [...document.querySelectorAll<HTMLElement>('.n-radio-button')].find(
    (button) => button.textContent === '合并转发',
  )!
  merged.click()
  document.querySelector<HTMLElement>('.forward-selection .n-checkbox')!.click()
  await flush()
  const submit = [...document.querySelectorAll<HTMLButtonElement>('.dialog-footer button')].find(
    (button) => button.textContent?.trim() === '转发',
  )!
  submit.click()
  await vi.waitFor(() => expect(request).toHaveBeenCalledOnce())
  expect(request.mock.calls[0]![0]).toMatchObject({
    mode: pb_msg.ForwardMode.FORWARD_MODE_MERGED,
    items: [
      { conv_id: '9', srv_msg_id: '10' },
      { conv_id: '9', srv_msg_id: '11' },
    ],
  })
})

it('submits 10000 targets as one task and shows one acceptance state', async () => {
  const { api } = await import('../src/api/client')
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42', session_id: '1' } as never)
  const request = vi.spyOn(chat, 'batchForward').mockResolvedValue({ accepted: true } as never)
  chat.conversations = Array.from({ length: 10000 }, (_, i) => ({
    conversation: { conv_id: String(i + 1), conv_type: 1 },
    settings: {},
    title: `target ${i}`,
  })) as Conversation[]
  const root = document.createElement('div')
  document.body.append(root)
  const app = createApp({
    render: () =>
      h(ForwardDialog, {
        messages: [{ conv_id: '1', conv_type: 1, msg_seq: '1', srv_msg_id: '1' } as Message],
      }),
  })
  app.mount(root)
  cleanup = () => {
    app.unmount()
    root.remove()
  }
  await flush()
  document.querySelector<HTMLElement>('.forward-selection .n-checkbox')!.click()
  await flush()
  const submit = [...document.querySelectorAll<HTMLButtonElement>('.dialog-footer button')].find(
    (button) => button.textContent?.trim() === '转发',
  )!
  submit.click()
  await vi.waitFor(() => expect(request).toHaveBeenCalledOnce())
  await vi.waitFor(() => expect(document.body.textContent).toContain('10000 个目标的任务已受理'))
  expect(document.querySelectorAll('.forward-state')).toHaveLength(0)
})
