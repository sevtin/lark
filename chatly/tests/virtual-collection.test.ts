// @vitest-environment happy-dom
import './helpers/virtual-layout'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, ref } from 'vue'
import VirtualCollection from '../src/components/VirtualCollection.vue'
import MessageHistory from '../src/components/MessageHistory.vue'
import { message } from './helpers/message-fixture'
import type { TimelineEntry } from '../src/models/timeline'
import type { ListViewport } from '../src/models/list'
import PagedList from '../src/components/PagedList.vue'
import { api } from '../src/api/client'
import ContactsPanel from '../src/components/ContactsPanel.vue'
import ConversationSidebar from '../src/components/ConversationSidebar.vue'
import { NMessageProvider } from 'naive-ui'
import { chat } from '../src/stores/chat'
import type { dto_friend } from '../src/api/contracts'

const cleanups: (() => void)[] = []
const rows = Array.from({ length: 10000 }, (_, index) => ({
  id: String(index),
  name: `row-${index}`,
}))
async function flush() {
  await nextTick()
  await new Promise((resolve) => setTimeout(resolve, 35))
  await nextTick()
}
beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, 'scrollTo').mockImplementation(function (
    this: HTMLElement,
    options?: ScrollToOptions | number,
    y?: number,
  ) {
    this.scrollTop = typeof options === 'number' ? y || 0 : options?.top || 0
    this.dispatchEvent(new Event('scroll'))
  })
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(480)
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(480)
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(
    new DOMRect(0, 0, 900, 480),
  )
})
afterEach(() => {
  cleanups.splice(0).forEach((cleanup) => cleanup())
  vi.restoreAllMocks()
})
function mountCollection(
  grid = false,
  variable = false,
  padding = { top: 0, bottom: 0 },
  startAtBottom = false,
) {
  const props = reactive({ items: rows, active: true })
  const onContentResize = vi.fn()
  const viewport = ref<ListViewport>()
  const container = document.createElement('div')
  document.body.append(container)
  const app = createApp({
    render: () =>
      h(
        VirtualCollection,
        {
          ref: viewport,
          onContentResize,
          ...props,
          itemKey: (row: object) => (row as { id: string }).id,
          itemSize: 80,
          itemResizable: variable,
          paddingTop: padding.top,
          paddingBottom: padding.bottom,
          startAtBottom,
          minItemWidth: grid ? 280 : undefined,
        },
        {
          default: ({ item }: { item: (typeof rows)[number] }) =>
            h('button', { class: 'test-row' }, item.name),
        },
      ),
  })
  app.mount(container)
  cleanups.push(() => {
    app.unmount()
    container.remove()
  })
  return { props, viewport, container, onContentResize }
}
describe('shared virtual collection', () => {
  it('opens a long message list at its last row as the viewport is measured', async () => {
    const { container, viewport } = mountCollection(false, true, { top: 40, bottom: 28 }, true)
    await nextTick()
    await nextTick()
    expect(viewport.value!.getScrollContainer()!.scrollTop).toBeGreaterThan(0)
    expect(container.textContent).toContain('row-9999')
    expect(container.textContent).not.toContain('row-0')
    expect(container.querySelectorAll('.test-row').length).toBeLessThan(100)
  })
  it('keeps a ten-thousand-row list bounded and can scroll to its last row', async () => {
    const { container, viewport } = mountCollection()
    await flush()
    expect(container.querySelectorAll('.test-row').length).toBeGreaterThan(0)
    expect(container.querySelectorAll('.test-row').length).toBeLessThan(100)
    const element = viewport.value!.getScrollContainer()!
    element.scrollTop = 9999 * 80
    element.dispatchEvent(new Event('scroll'))
    await flush()
    expect(container.textContent).toContain('row-9999')
    expect(container.textContent).not.toContain('row-0')
    expect(container.querySelectorAll('.test-row').length).toBeLessThan(100)
  })
  it('reuses the viewport and scroll window across repeated panel switches', async () => {
    const { props, viewport, container } = mountCollection()
    await flush()
    const element = viewport.value!.getScrollContainer()!
    element.scrollTop = 4000
    element.dispatchEvent(new Event('scroll'))
    await flush()
    const before = container.querySelector('.test-row')?.textContent
    for (let iteration = 0; iteration < 20; iteration++) {
      props.active = false
      await flush()
      expect(container.querySelectorAll('.test-row')).toHaveLength(0)
      props.active = true
      await flush()
      expect(viewport.value!.getScrollContainer()).toBe(element)
      expect(container.querySelector('.test-row')?.textContent).toBe(before)
      expect(container.querySelectorAll('.test-row').length).toBeLessThan(100)
    }
  })
  it('reports viewport height changes even when the rows keep their sizes', async () => {
    const BaseObserver = ResizeObserver
    const listeners = new Map<Element, Set<() => void>>()
    class TestObserver extends BaseObserver {
      constructor(private notify: ResizeObserverCallback) {
        super(notify)
      }
      override observe(target: Element) {
        super.observe(target)
        const callbacks = listeners.get(target) || new Set()
        callbacks.add(() => {
          const entry = { target, contentRect: new DOMRect(0, 0, 900, 320) }
          this.notify([entry as ResizeObserverEntry], this)
        })
        listeners.set(target, callbacks)
      }
    }
    vi.stubGlobal('ResizeObserver', TestObserver)
    try {
      const { viewport, onContentResize } = mountCollection(false, true)
      await flush()
      onContentResize.mockClear()
      const element = viewport.value!.getScrollContainer()!
      listeners.get(element)?.forEach((notify) => notify())
      expect(onContentResize).toHaveBeenCalledOnce()
    } finally {
      vi.unstubAllGlobals()
    }
  })
  it('honors a new scroll target while restoring a reactivated list', async () => {
    const { props, viewport } = mountCollection()
    await flush()
    const element = viewport.value!.getScrollContainer()!
    element.scrollTop = 4000
    element.dispatchEvent(new Event('scroll'))
    props.active = false
    await flush()
    props.active = true
    await nextTick()
    viewport.value!.scrollTo({ top: 4800 })
    await flush()
    expect(element.scrollTop).toBe(4800)
  })
  it('uses the same viewport for responsive grids and measured-height records', async () => {
    const grid = mountCollection(true)
    const variable = mountCollection(false, true)
    await flush()
    expect(
      grid.container.querySelector('.virtual-collection-grid-row')?.getAttribute('style'),
    ).toContain('repeat(3,')
    expect(grid.container.querySelectorAll('.test-row').length).toBeLessThan(100)
    expect(variable.container.querySelectorAll('.test-row').length).toBeLessThan(100)
  })
  it('preserves an anchor inside the viewport after prepending with scroll-content padding', async () => {
    const { container, viewport, props } = mountCollection(false, true, { top: 40, bottom: 28 })
    await flush()
    const firstRow = container.querySelector<HTMLElement>('[data-list-key="0"]')!
    vi.mocked(HTMLElement.prototype.getBoundingClientRect).mockImplementation(function (
      this: HTMLElement,
    ) {
      return this === firstRow ? new DOMRect(0, 40, 900, 80) : new DOMRect(0, 0, 900, 480)
    })
    const anchor = viewport.value!.captureAnchor()
    expect(anchor).toEqual({ key: '0', offset: 40 })
    props.items = [{ id: 'older', name: 'older' }, ...props.items]
    await flush()
    await viewport.value!.restoreAnchor(anchor)
    expect(viewport.value!.getScrollContainer()!.scrollTop).toBe(80)
  })
  it('virtualizes accumulated API pages and does not refetch when changing visibility', async () => {
    const request = vi.spyOn(api, 'call').mockResolvedValue({
      items: rows.map((row) => ({ ...row, request_id: row.id })),
      has_more: false,
    } as never)
    const props = reactive({ active: true })
    const container = document.createElement('div')
    document.body.append(container)
    const app = createApp({
      render: () =>
        h(
          PagedList<'api/friend/request_list'>,
          {
            endpoint: 'api/friend/request_list',
            itemKey: (item: dto_friend.FriendRequest) => item.request_id,
            ...props,
          },
          {
            default: ({ item }: { item: (typeof rows)[number] }) =>
              h('button', { class: 'test-row' }, item.name),
          },
        ),
    })
    app.mount(container)
    cleanups.push(() => {
      app.unmount()
      container.remove()
    })
    await flush()
    expect(container.querySelectorAll('.test-row').length).toBeGreaterThan(0)
    expect(container.querySelectorAll('.test-row').length).toBeLessThan(100)
    props.active = false
    await flush()
    expect(container.querySelectorAll('.test-row')).toHaveLength(0)
    props.active = true
    await flush()
    expect(request).toHaveBeenCalledTimes(1)
  })
  it('restores friends after visiting every contact tab without losing the retained viewport', async () => {
    chat.friends = rows.map((row) => ({
      friend_uid: row.id,
      conv_id: row.id,
      nickname: row.name,
      remark: '',
      deleted_ts: 0,
    })) as dto_friend.Friend[]
    chat.groups = []
    vi.spyOn(api, 'call').mockResolvedValue({ items: [], has_more: false } as never)
    const container = document.createElement('div')
    document.body.append(container)
    const app = createApp({
      render: () => h(NMessageProvider, null, { default: () => h(ContactsPanel) }),
    })
    app.mount(container)
    cleanups.push(() => {
      app.unmount()
      container.remove()
      chat.reset()
    })
    await flush()
    const pane = () =>
      [...container.querySelectorAll<HTMLElement>('.n-tab-pane')].find(
        (el) => el.style.display !== 'none',
      )!
    const originalViewport = pane().querySelector('.v-vl')
    expect(pane().querySelectorAll('.contact-card').length).toBeGreaterThan(0)
    const scrollElement = originalViewport as HTMLElement
    scrollElement.scrollTop = 4000
    scrollElement.dispatchEvent(new Event('scroll'))
    await flush()
    const firstVisibleFriend = pane().querySelector('.contact-card b')?.textContent
    // Vueuc activated 回调在标签页解除 display:none 之前执行。
    vi.spyOn(scrollElement, 'scrollTo').mockImplementation(function (
      this: HTMLElement,
      options?: ScrollToOptions | number,
      y?: number,
    ) {
      const hidden = this.closest<HTMLElement>('.n-tab-pane')?.style.display === 'none'
      this.scrollTop = hidden ? 0 : typeof options === 'number' ? y || 0 : options?.top || 0
      this.dispatchEvent(new Event('scroll'))
    })
    for (const label of ['群聊', '新的朋友', '添加朋友 / 群']) {
      const tabs = [...container.querySelectorAll<HTMLElement>('.n-tabs-tab')]
      tabs.find((el) => el.textContent?.includes(label))!.click()
      await flush()
      expect(pane().textContent).not.toContain('row-0')
      ;[...container.querySelectorAll<HTMLElement>('.n-tabs-tab')]
        .find((el) => el.textContent?.includes('好友'))!
        .click()
      await flush()
      expect(pane().querySelectorAll('.contact-card').length).toBeGreaterThan(0)
      expect(pane().querySelectorAll('.contact-card').length).toBeLessThan(100)
      expect(pane().querySelector('.v-vl')).toBe(originalViewport)
      expect(scrollElement.scrollTop).toBe(4000)
      expect(pane().querySelector('.contact-card b')?.textContent).toBe(firstVisibleFriend)
    }
  })
})

function mountConversationSidebar() {
  const row = {
    conversation: { conv_id: '90', conv_type: 2 },
    settings: { pinned_order: 1, mute_until_ts: '18446744073709551615' },
    title: '项目群',
    unread_count: 3,
  }
  const other = { ...row, conversation: { conv_id: '91', conv_type: 2 }, title: '另一个群' }
  chat.conversations = [row, other] as never
  const select = vi.fn()
  const setting = vi.fn()
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () =>
      h(ConversationSidebar, {
        status: 'online',
        pendingSettings: new Set<string>(),
        onSelect: select,
        onSetting: setting,
      }),
  })
  app.mount(host)
  cleanups.push(() => {
    app.unmount()
    host.remove()
    chat.reset()
  })
  return { host, select, setting, row }
}

it('opens setting actions from the row button and context menu without opening a chat', async () => {
  const { host, select, setting, row } = mountConversationSidebar()
  await flush()
  expect(host.querySelector('.conversation-pin')).not.toBeNull()
  expect(host.querySelector('.is-muted .unread-count')?.textContent?.trim()).toBe('3')
  const conversation = host.querySelector<HTMLButtonElement>('.conversation-item')!
  expect(conversation.hasAttribute('aria-label')).toBe(false)
  expect(conversation.textContent).toContain('开始一段新的对话')
  expect(conversation.querySelector('.sr-only')?.textContent).toContain('3 条未读消息')
  expect(conversation.querySelector('.unread-count')?.getAttribute('aria-hidden')).toBe('true')
  const choose = async (label: string) => {
    await flush()
    const option = [...document.querySelectorAll<HTMLElement>('.n-dropdown-option-body')].find(
      (el) => el.textContent?.includes(label),
    )
    expect(option).toBeDefined()
    option!.click()
    await nextTick()
  }
  host.querySelector<HTMLButtonElement>('.conversation-more')!.click()
  await choose('取消置顶')
  expect(setting).toHaveBeenCalledWith('unpin', row)
  host
    .querySelector('.conversation-item')!
    .dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, clientX: 80, clientY: 75 }))
  await choose('关闭免打扰')
  expect(setting).toHaveBeenCalledWith('unmute', row)
  expect(select).not.toHaveBeenCalled()
})

it('retires the menu when its row leaves the unread filter or moves', async () => {
  const { host, setting } = mountConversationSidebar()
  await flush()
  host.querySelectorAll<HTMLButtonElement>('.filter-tabs button')[1]!.click()
  await flush()
  const open = async () => {
    host.querySelector<HTMLButtonElement>('.conversation-more')!.click()
    await flush()
    expect(document.querySelector('.n-dropdown-option-body')).not.toBeNull()
  }
  await open()
  chat.conversations[0]!.unread_count = 0
  await flush()
  expect(document.querySelector('.n-dropdown-option-body')).toBeNull()
  chat.conversations[0]!.unread_count = 2
  await flush()
  expect(document.querySelector('.n-dropdown-option-body')).toBeNull()
  await open()
  chat.conversations.reverse()
  await flush()
  expect(document.querySelector('.n-dropdown-option-body')).toBeNull()
  expect(setting).not.toHaveBeenCalled()
})

it('opens the first matching conversation from search and explains empty filters', async () => {
  const { host, select } = mountConversationSidebar()
  await flush()
  const search = host.querySelector<HTMLInputElement>('.conversation-search input')!
  expect(search.placeholder).toBe('搜索会话或最近消息')
  expect(search.getAttribute('aria-label')).toBe('搜索会话或最近消息')
  search.value = '另一个'
  search.dispatchEvent(new Event('input', { bubbles: true }))
  await flush()
  expect(host.querySelectorAll('.conversation-item')).toHaveLength(1)
  search.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Escape', isComposing: true, bubbles: true }),
  )
  await flush()
  expect(search.value).toBe('另一个')
  search.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
  expect(select).toHaveBeenCalledWith(expect.objectContaining({ title: '另一个群' }))
  search.value = '不存在'
  search.dispatchEvent(new Event('input', { bubbles: true }))
  await flush()
  expect(host.textContent).toContain('没有匹配的会话或最近消息')
  const showAll = [...host.querySelectorAll<HTMLButtonElement>('.sidebar-empty button')].find(
    (button) => button.textContent?.includes('查看全部会话'),
  )
  showAll!.click()
  await flush()
  expect(host.querySelectorAll('.conversation-item')).toHaveLength(2)
  expect(search.value).toBe('')
})

it('keeps the unread filter compact while exposing the exact conversation count', async () => {
  const { host } = mountConversationSidebar()
  chat.conversations = Array.from({ length: 100 }, (_, index) => ({
    conversation: { conv_id: String(index + 1), conv_type: 1 },
    settings: {},
    title: `会话 ${index + 1}`,
    unread_count: 1,
  })) as never
  await flush()
  const unread = host.querySelectorAll<HTMLButtonElement>('.filter-tabs button')[1]!
  expect(unread.textContent).toContain('99+')
  expect(unread.getAttribute('aria-label')).toBe('未读，100 个会话')
})

it('lets a reader drag the actual Naive UI scrollbar away from the latest messages', async () => {
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (
    this: HTMLElement,
  ) {
    return this.classList.contains('v-vl-items') ? 8000 : 480
  })
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(8000)
  vi.spyOn(HTMLElement.prototype, 'scrollTo').mockImplementation(function (
    this: HTMLElement,
    options?: ScrollToOptions | number,
    y?: number,
  ) {
    const top = typeof options === 'number' ? y || 0 : options?.top || 0
    // Browser scrollTop clamps the virtual list's bottom sentinel to its extent.
    this.scrollTop = Math.max(0, Math.min(top, this.scrollHeight - this.clientHeight))
    this.dispatchEvent(new Event('scroll'))
  })
  const props = reactive({ following: true })
  const items: TimelineEntry[] = Array.from({ length: 100 }, (_, index) => ({
    key: String(index + 1),
    type: 'message',
    showTime: false,
    message: message(String(index + 1)),
  }))
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () =>
      h(MessageHistory, {
        items,
        ...props,
        loading: false,
        hasMore: true,
        active: true,
        filtered: false,
        loadOlder: async () => {},
        loadLatest: async () => {},
        onFollowingChange: (value: boolean) => {
          props.following = value
        },
      }),
  })
  app.mount(host)
  cleanups.push(() => {
    app.unmount()
    host.remove()
  })
  await flush()
  host.querySelector('.n-scrollbar')!.dispatchEvent(new MouseEvent('mouseenter'))
  await flush()
  const thumb = host.querySelector<HTMLElement>('.n-scrollbar-rail__scrollbar')!
  expect(thumb).not.toBeNull()
  thumb.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, pointerType: 'mouse' }))
  const element = host.querySelector<HTMLElement>('.v-vl')!
  // happy-dom has no native drag/layout engine. Model the viewport position
  // change produced by dragging this actual scrollbar control.
  element.scrollTop -= 500
  expect(element.scrollHeight - element.scrollTop - element.clientHeight).toBeGreaterThan(96)
  element.dispatchEvent(new Event('scroll'))
  await flush()
  window.dispatchEvent(new PointerEvent('pointerup'))
  expect(props.following).toBe(false)
  expect(host.querySelector('.history-jump-button')).not.toBeNull()
})
