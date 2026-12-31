// @vitest-environment happy-dom
import { expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import MessageHistory from '../src/components/MessageHistory.vue'
import type { TimelineEntry } from '../src/models/timeline'
import { message } from './helpers/message-fixture'
// happy-dom has no layout engine; deliver the ResizeObserver events a browser emits.
vi.hoisted(() => {
  class LayoutObserver {
    private targets = new Set<Element>()
    constructor(private callback: ResizeObserverCallback) {}
    observe(target: Element) {
      this.targets.add(target)
      queueMicrotask(() => {
        if (!this.targets.has(target)) return
        const height = target.classList.contains('virtual-collection-row') ? 60 : 480
        const size = [{ blockSize: height, inlineSize: 900 }]
        this.callback(
          [
            {
              target,
              contentRect: new DOMRect(0, 0, 900, height),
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

it('renders the trailing message when short recall notices fill the viewport', async () => {
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(480)
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(480)
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(
    new DOMRect(0, 0, 900, 480),
  )
  // Seven 60px notices leave 60px of the viewport for the following ordinary message.
  const items: TimelineEntry[] = Array.from({ length: 8 }, (_, index) => ({
    key: String(index + 1),
    type: 'message',
    showTime: false,
    message: { ...message(String(index + 1)), status: index < 7 ? 1 : 0 },
  }))
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () =>
      h(
        MessageHistory,
        {
          items,
          loading: false,
          hasMore: false,
          following: false,
          active: true,
          filtered: false,
          loadOlder: async () => {},
          loadLatest: async () => {},
        },
        {
          default: ({ item }: { item: TimelineEntry }) =>
            h('span', item.key === '8' ? 'message 5' : 'recalled'),
        },
      ),
  })
  try {
    app.mount(host)
    await nextTick()
    await new Promise((resolve) => setTimeout(resolve, 40))
    await nextTick()
    expect(host.textContent).toContain('message 5')
  } finally {
    app.unmount()
    host.remove()
    vi.restoreAllMocks()
  }
})
