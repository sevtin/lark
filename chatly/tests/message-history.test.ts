// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, reactive, ref } from 'vue'
import MessageHistory from '../src/components/MessageHistory.vue'
import type { TimelineEntry } from '../src/models/timeline'
import { message } from './helpers/message-fixture'

const viewport = vi.hoisted(() => ({
  capture: vi.fn(),
  restore: vi.fn(),
  scroll: vi.fn(),
  resize: vi.fn(),
}))
vi.mock('../src/components/VirtualCollection.vue', () => ({
  default: defineComponent({
    props: ['items'],
    emits: ['scroll', 'contentResize'],
    setup(_props, { expose, emit, slots }) {
      const element = ref<HTMLElement>()
      viewport.resize.mockImplementation(() => emit('contentResize'))
      expose({
        isScrollInputTarget: (target: EventTarget | null) => target === element.value,
        getScrollContainer: () => element.value,
        captureAnchor: viewport.capture,
        restoreAnchor: viewport.restore,
        scrollTo: (...args: unknown[]) => {
          viewport.scroll(...args)
          if (element.value)
            element.value.scrollTop = Math.max(
              0,
              element.value.scrollHeight - element.value.clientHeight,
            )
        },
      })
      return () =>
        h(
          'div',
          {
            ref: element,
            class: 'test-viewport',
            onScroll: (event: Event) => emit('scroll', event),
          },
          slots.empty?.(),
        )
    },
  }),
}))
const cleanups: (() => void)[] = []
afterEach(() => {
  cleanups.splice(0).forEach((cleanup) => cleanup())
  vi.restoreAllMocks()
  vi.clearAllMocks()
})
const entry = (seq: string): TimelineEntry => ({
  key: seq,
  type: 'message',
  message: message(seq),
  showTime: false,
})
async function flush() {
  await nextTick()
  await nextTick()
  await nextTick()
}
async function mount(overrides: Record<string, unknown> = {}) {
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(1000)
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(400)
  viewport.capture.mockReturnValue({ key: '1', offset: -8 })
  viewport.restore.mockResolvedValue(undefined)
  const props = reactive({
    items: [entry('1'), entry('2')],
    loading: false,
    hasMore: true,
    following: true,
    active: true,
    filtered: false,
    loadOlder: vi.fn(async () => {}),
    loadLatest: vi.fn(async () => {}),
    ...overrides,
  })
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () =>
      h(MessageHistory, {
        ...props,
        onFollowingChange: (value: boolean) => {
          props.following = value
        },
      }),
  })
  app.mount(host)
  await flush()
  cleanups.push(() => {
    app.unmount()
    host.remove()
  })
  const scroll = async (top: number, userInput = true) => {
    const target = host.querySelector<HTMLElement>('.test-viewport')!
    if (userInput)
      target.dispatchEvent(
        new WheelEvent('wheel', { deltaY: top < target.scrollTop ? -1 : 1, bubbles: true }),
      )
    target.scrollTop = top
    target.dispatchEvent(new Event('scroll'))
    await flush()
  }
  const click = async (selector: string) => {
    host.querySelector<HTMLButtonElement>(selector)!.click()
    await flush()
  }
  return { props, host, scroll, click }
}
it('positions at the bottom as soon as initial messages arrive while loading continues', async () => {
  const { props, host } = await mount({ items: [], loading: true })
  viewport.scroll.mockClear()
  props.items = [entry('1'), entry('2')]
  await flush()
  expect(viewport.scroll).toHaveBeenCalledWith({ position: 'bottom' })
  expect(props.loading).toBe(true)
  viewport.scroll.mockClear()
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(1400)
  viewport.resize()
  await flush()
  expect(viewport.scroll).toHaveBeenCalledWith({ position: 'bottom' })
  expect(host.querySelector<HTMLElement>('.test-viewport')!.scrollTop).toBe(1000)
  props.loading = false
  await flush()
  expect(viewport.scroll).toHaveBeenCalledWith({ position: 'bottom' })
  expect(props.loadOlder).not.toHaveBeenCalled()
  expect(host.textContent).not.toContain('中间历史')
  await vi.waitFor(() => expect(host.querySelector('.history-jump-button')).toBeNull())
})
it('follows resized message content at the bottom but preserves a history reader', async () => {
  const { props, host, scroll } = await mount()
  viewport.scroll.mockClear()
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(1200)
  viewport.resize()
  await flush()
  expect(viewport.scroll).toHaveBeenCalledWith({ position: 'bottom' })
  expect(host.querySelector<HTMLElement>('.test-viewport')!.scrollTop).toBe(800)
  expect(props.following).toBe(true)
  await scroll(300)
  viewport.scroll.mockClear()
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(1400)
  viewport.resize()
  await flush()
  expect(viewport.scroll).not.toHaveBeenCalled()
  expect(host.querySelector<HTMLElement>('.test-viewport')!.scrollTop).toBe(300)
  expect(props.following).toBe(false)
})
it('lets the user stop following while initial loading is still in progress', async () => {
  const { props, host, scroll } = await mount({ loading: true })
  await scroll(300)
  expect(props.following).toBe(false)
  viewport.scroll.mockClear()
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(1400)
  viewport.resize()
  await flush()
  props.loading = false
  await flush()
  expect(viewport.scroll).not.toHaveBeenCalled()
  expect(host.querySelector<HTMLElement>('.test-viewport')!.scrollTop).toBe(300)
  expect(props.loadOlder).not.toHaveBeenCalled()
})
it('does not apply a queued bottom scroll after switching to search results', async () => {
  const { props } = await mount({ loading: true })
  viewport.scroll.mockClear()
  viewport.resize()
  props.filtered = true
  props.items = [entry('1')]
  await flush()
  expect(viewport.scroll).not.toHaveBeenCalled()
})
it('retains following when virtual row measurement causes a scroll event', async () => {
  const { props, host, scroll } = await mount()
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(1200)
  await scroll(600, false)
  expect(props.following).toBe(true)
  expect(host.querySelector<HTMLElement>('.test-viewport')!.scrollTop).toBe(800)
})
it('loads near the top once and restores the visible message anchor', async () => {
  let finish!: () => void
  const { props, host, scroll } = await mount({
    loadOlder: vi.fn(
      () =>
        new Promise<void>((resolve) => {
          finish = resolve
        }),
    ),
  })
  await scroll(40)
  await scroll(20)
  expect(props.loadOlder).toHaveBeenCalledTimes(1)
  expect(props.following).toBe(false)
  expect(host.textContent).toContain('正在加载消息')
  props.items = [entry('0'), ...props.items]
  finish()
  await flush()
  expect(viewport.restore).toHaveBeenCalledWith({ key: '1', offset: -8 })
  expect(host.querySelector('.history-jump-button')).not.toBeNull()
})
it('restores the reading anchor on return when an older page arrived while hidden', async () => {
  let finish!: () => void
  const { props, scroll } = await mount({
    loadOlder: vi.fn(
      () =>
        new Promise<void>((resolve) => {
          finish = resolve
        }),
    ),
  })
  await scroll(40)
  props.active = false
  await flush()
  props.items = [entry('0'), ...props.items]
  finish()
  await flush()
  expect(viewport.restore).not.toHaveBeenCalled()
  props.active = true
  await flush()
  expect(viewport.restore).toHaveBeenCalledWith({ key: '1', offset: -8 })
  expect(props.following).toBe(false)
  props.active = false
  await flush()
  props.active = true
  await flush()
  expect(viewport.restore).toHaveBeenCalledTimes(1)
})
it('keeps incoming messages from moving a reader and explicitly returns to latest', async () => {
  const { props, host, scroll, click } = await mount()
  await scroll(300)
  viewport.scroll.mockClear()
  props.items = [...props.items, entry('3')]
  await flush()
  expect(viewport.scroll).not.toHaveBeenCalled()
  expect(host.querySelector('[aria-label="回到最新消息"]')).not.toBeNull()
  await click('[aria-label="回到最新消息"]')
  expect(props.loadLatest).toHaveBeenCalledTimes(1)
  expect(viewport.scroll).toHaveBeenCalledWith({ position: 'bottom' })
  expect(props.following).toBe(true)
  await vi.waitFor(() => expect(host.querySelector('.history-jump-button')).toBeNull())
})
it('shows an inline retry on history failure and a quiet beginning after completion', async () => {
  const loadOlder = vi.fn().mockRejectedValueOnce(new Error('offline')).mockResolvedValue(undefined)
  const { host, props, scroll, click } = await mount({ loadOlder })
  await scroll(0)
  expect(host.textContent).toContain('加载失败，点击重试')
  host
    .querySelector('.message-history')!
    .dispatchEvent(new WheelEvent('wheel', { deltaY: -100, bubbles: true }))
  await flush()
  expect(loadOlder).toHaveBeenCalledTimes(1)
  await click('.history-retry')
  expect(loadOlder).toHaveBeenCalledTimes(2)
  props.hasMore = false
  await flush()
  expect(host.textContent).toContain('已到最早消息')
})
it('does not restore an old conversation after unmounting during a request', async () => {
  let finish!: () => void
  const { scroll } = await mount({
    loadOlder: vi.fn(
      () =>
        new Promise<void>((resolve) => {
          finish = resolve
        }),
    ),
  })
  await scroll(0)
  cleanups.pop()!()
  finish()
  await flush()
  expect(viewport.restore).not.toHaveBeenCalled()
})
it('restores the original reading anchor after refining and clearing a search', async () => {
  const { props, scroll } = await mount()
  await scroll(300)
  viewport.capture.mockReturnValue({ key: '2', offset: -12 })
  props.filtered = true
  props.items = [entry('1')]
  await flush()
  await scroll(0)
  props.items = []
  await flush()
  expect(viewport.capture).toHaveBeenCalledTimes(1)
  expect(viewport.restore).not.toHaveBeenCalled()
  props.filtered = false
  props.items = [entry('1'), entry('2')]
  await flush()
  expect(viewport.restore).toHaveBeenCalledWith({ key: '2', offset: -12 })
  expect(props.following).toBe(false)
  expect(props.loadOlder).not.toHaveBeenCalled()
})
it.each([
  { following: true, closeEarly: true },
  { following: true, closeEarly: false },
  { following: false, closeEarly: true },
  { following: false, closeEarly: false },
])(
  'preserves reading state after manual search pagination %o',
  async ({ following, closeEarly }) => {
    let finish!: () => void
    const { props, scroll, click } = await mount({
      loadOlder: vi.fn(
        () =>
          new Promise<void>((resolve) => {
            finish = resolve
          }),
      ),
    })
    if (!following) await scroll(300)
    viewport.capture.mockReturnValue({ key: '2', offset: -12 })
    props.filtered = true
    props.items = [entry('1')]
    await flush()
    await scroll(0)
    viewport.capture.mockReturnValue({ key: '1', offset: 40 })
    viewport.scroll.mockClear()
    await click('.history-more')
    expect(props.loadOlder).toHaveBeenCalledOnce()
    if (closeEarly) {
      props.filtered = false
      props.items = [entry('1'), entry('2')]
      await flush()
      viewport.restore.mockClear()
    }
    if (closeEarly) props.items = [entry('0'), entry('1'), entry('2')]
    finish()
    await flush()
    if (!closeEarly) {
      props.filtered = false
      props.items = [entry('0'), entry('1'), entry('2')]
      await flush()
    }
    expect(props.following).toBe(following)
    if (following) expect(viewport.scroll).toHaveBeenCalledWith({ position: 'bottom' })
    else expect(viewport.restore).toHaveBeenLastCalledWith({ key: '2', offset: -12 })
  },
)
it('does not auto-load or show navigation while filtering loaded messages', async () => {
  const { props, host, scroll } = await mount({ filtered: true })
  await scroll(0)
  expect(props.loadOlder).not.toHaveBeenCalled()
  await vi.waitFor(() => expect(host.querySelector('.history-jump-button')).toBeNull())
})
it('retains the return control after a latest request fails even if the store enabled following', async () => {
  const { props, host, click } = await mount({ following: false })
  props.loadLatest = vi.fn(async () => {
    props.following = true
    throw new Error('offline')
  })
  await flush()
  await click('[aria-label="回到最新消息"]')
  await vi.waitFor(() => expect(host.textContent).toContain('暂时无法回到最新消息，请重试'))
  expect(host.querySelector('.history-jump-button')).not.toBeNull()
})

it('preserves the newer reading position when the user scrolls during history loading', async () => {
  let finish!: () => void
  const { scroll } = await mount({
    loadOlder: vi.fn(
      () =>
        new Promise<void>((resolve) => {
          finish = resolve
        }),
    ),
  })
  await scroll(40)
  viewport.capture.mockReturnValue({ key: '2', offset: -16 })
  await scroll(200)
  finish()
  await flush()
  expect(viewport.restore).toHaveBeenCalledWith({ key: '2', offset: -16 })
})

it('keeps following after layout scroll events with unchanged content height', async () => {
  const { props, host } = await mount()
  const target = host.querySelector<HTMLElement>('.test-viewport')!
  target.scrollTop = 300
  target.dispatchEvent(new Event('scroll'))
  await flush()
  expect(props.following).toBe(true)
  expect(target.scrollTop).toBe(600)
  expect(props.loadOlder).not.toHaveBeenCalled()
})

it('consumes old scroll intent when explicitly returning to latest', async () => {
  const { props, host, scroll, click } = await mount()
  await scroll(300)
  expect(props.following).toBe(false)
  await click('.history-jump-button')
  expect(props.following).toBe(true)
  // The virtual list adjusts its anchor after replacing the latest fragment.
  const target = host.querySelector<HTMLElement>('.test-viewport')!
  target.scrollTop = 300
  target.dispatchEvent(new Event('scroll'))
  await flush()
  expect(props.following).toBe(true)
  expect(target.scrollTop).toBe(600)
})

it('continues touch momentum and resumes following when it reaches the bottom', async () => {
  const { props, host } = await mount({ following: false })
  let time = 1000
  vi.spyOn(performance, 'now').mockImplementation(() => time)
  const target = host.querySelector<HTMLElement>('.test-viewport')!
  target.dispatchEvent(new Event('touchmove', { bubbles: true }))
  for (const [elapsed, top] of [
    [100, 300],
    [250, 400],
    [400, 500],
    [550, 600],
  ]) {
    time = 1000 + elapsed!
    target.scrollTop = top!
    target.dispatchEvent(new Event('scroll'))
    await flush()
  }
  expect(props.following).toBe(true)
})

it('does not leave following when a control-wheel gesture zooms the page', async () => {
  const { props, host } = await mount()
  const event = new WheelEvent('wheel', { deltaY: -100, ctrlKey: true, bubbles: true })
  // happy-dom WheelEvent omits MouseEvent modifier properties.
  Object.defineProperty(event, 'ctrlKey', { value: true })
  host.querySelector('.test-viewport')!.dispatchEvent(event)
  await flush()
  expect(props.following).toBe(true)
  expect(props.loadOlder).not.toHaveBeenCalled()
})

it('does not treat space on a message action button as scrolling input', async () => {
  const { props, host } = await mount()
  const target = host.querySelector<HTMLElement>('.test-viewport')!
  const action = document.createElement('button')
  target.append(action)
  action.dispatchEvent(new KeyboardEvent('keydown', { key: ' ', bubbles: true }))
  // Opening the action changes virtual layout without a scrolling gesture.
  target.scrollTop = 300
  target.dispatchEvent(new Event('scroll'))
  await flush()
  expect(props.following).toBe(true)
})

it.each(['blur', 'inactive'] as const)(
  'ends an old scrollbar gesture after %s',
  async (transition) => {
    const { props, host } = await mount()
    const target = host.querySelector<HTMLElement>('.test-viewport')!
    target.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, pointerType: 'mouse' }))
    if (transition === 'blur') window.dispatchEvent(new Event('blur'))
    else {
      props.active = false
      await flush()
      props.active = true
      await flush()
    }
    target.scrollTop = 300
    target.dispatchEvent(new Event('scroll'))
    await flush()
    expect(props.following).toBe(true)
  },
)

it.each(['wheel', 'ArrowDown', 'PageDown', 'End', ' '])(
  'keeps following after %s at the bottom and new message layout',
  async (input) => {
    const { props, host } = await mount()
    const target = host.querySelector<HTMLElement>('.test-viewport')!
    if (input === 'wheel')
      target.dispatchEvent(new WheelEvent('wheel', { deltaY: 100, bubbles: true }))
    else target.dispatchEvent(new KeyboardEvent('keydown', { key: input, bubbles: true }))
    props.items.push(entry('3'))
    await flush()
    // Virtual row measurement can adjust the viewport after the initial positioning.
    target.scrollTop = 300
    target.dispatchEvent(new Event('scroll'))
    await flush()
    expect(props.following).toBe(true)
  },
)

it('keeps following when all available history fits and an upward wheel cannot move it', async () => {
  const { props, host } = await mount({ hasMore: false })
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(300)
  viewport.resize()
  await flush()
  const target = host.querySelector<HTMLElement>('.test-viewport')!
  // The viewport is now taller than the entire conversation and clamps to zero.
  target.scrollTop = 0
  target.dispatchEvent(new WheelEvent('wheel', { deltaY: -100, bubbles: true }))
  await flush()
  expect(props.loadOlder).not.toHaveBeenCalled()
  expect(props.following).toBe(true)
})

it('loads older history at the upper edge even when the current fragment fits', async () => {
  const { props, host } = await mount({ hasMore: true })
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(300)
  viewport.resize()
  await flush()
  const target = host.querySelector<HTMLElement>('.test-viewport')!
  target.scrollTop = 0
  target.dispatchEvent(new WheelEvent('wheel', { deltaY: -100, bubbles: true }))
  await flush()
  expect(props.loadOlder).toHaveBeenCalledTimes(1)
  expect(props.following).toBe(false)
})

it('does not stop following for a blocked edge gesture during initial loading', async () => {
  const { props, host } = await mount({ hasMore: true, loading: true })
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(300)
  viewport.resize()
  await flush()
  const target = host.querySelector<HTMLElement>('.test-viewport')!
  target.scrollTop = 0
  target.dispatchEvent(new WheelEvent('wheel', { deltaY: -100, bubbles: true }))
  await flush()
  expect(props.loadOlder).not.toHaveBeenCalled()
  expect(props.following).toBe(true)
})
