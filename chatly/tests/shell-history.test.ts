// @vitest-environment happy-dom
import type { DetachedWindowAPI } from 'happy-dom'
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref } from 'vue'
import { NMessageProvider } from 'naive-ui'
import Shell from '../src/views/Shell.vue'
import { chat } from '../src/stores/chat'
import { message, setupMessages } from './helpers/message-fixture'

vi.mock('../src/api/connection', () => ({
  ChatConnection: class {
    state = { status: 'online' }
    start() {}
    stop() {}
  },
}))
vi.mock('../src/components/MessageHistory.vue', () => ({
  default: defineComponent({
    inheritAttrs: false,
    props: ['items'],
    emits: ['followingChange'],
    setup(props, { emit, slots }) {
      const rowsVisible = ref(true)
      return () => [
        h('button', { class: 'test-browse', onClick: () => emit('followingChange', false) }),
        h('button', { class: 'test-follow', onClick: () => emit('followingChange', true) }),
        h('button', {
          class: 'test-recycle-rows',
          onClick: () => {
            rowsVisible.value = false
          },
        }),
        ...(rowsVisible.value
          ? (props.items || []).map((item: unknown) => slots.default?.({ item }))
          : []),
      ]
    },
  }),
}))
afterEach(() => {
  chat.reset()
  vi.restoreAllMocks()
})

it('applies history following events to the store and invalidates the previous viewport', async () => {
  vi.spyOn(chat, 'start').mockResolvedValue()
  chat.selected = { conversation: { conv_id: '90', conv_type: 1 }, settings: {} } as never
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({ render: () => h(NMessageProvider, null, { default: () => h(Shell) }) })
  const errors = vi.fn()
  app.config.errorHandler = errors
  try {
    app.mount(host)
    await nextTick()
    const view = chat.history.view
    expect(chat.history.following).toBe(true)
    host.querySelector<HTMLButtonElement>('.test-browse')!.click()
    await nextTick()
    expect(errors).not.toHaveBeenCalled()
    expect(chat.history.following).toBe(false)
    expect(chat.history.view).toBe(view + 1)
    host.querySelector<HTMLButtonElement>('.test-follow')!.click()
    await nextTick()
    expect(errors).not.toHaveBeenCalled()
    expect(chat.history.following).toBe(true)
    expect(chat.history.view).toBe(view + 2)
  } finally {
    app.unmount()
    host.remove()
  }
})

it('focuses chat search and clears its filter when closing it', async () => {
  vi.spyOn(chat, 'start').mockResolvedValue()
  chat.selected = { conversation: { conv_id: '90', conv_type: 1 }, settings: {} } as never
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({ render: () => h(NMessageProvider, null, { default: () => h(Shell) }) })
  try {
    app.mount(host)
    await nextTick()
    const searchButton = host.querySelector<HTMLButtonElement>('button[aria-label="搜索消息"]')!
    searchButton.click()
    await nextTick()
    const search = host.querySelector<HTMLInputElement>('.history-search input')!
    expect(search.getAttribute('aria-label')).toBe('搜索已加载的消息')
    await vi.waitFor(() => expect(document.activeElement).toBe(search))
    search.value = '旧关键词'
    search.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    search.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'Escape', isComposing: true, bubbles: true }),
    )
    await nextTick()
    expect(host.querySelector('.history-search')).not.toBeNull()
    search.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await nextTick()
    expect(host.querySelector('.history-search')).toBeNull()
    searchButton.click()
    await nextTick()
    expect(host.querySelector<HTMLInputElement>('.history-search input')?.value).toBe('')
  } finally {
    app.unmount()
    host.remove()
  }
})

it('opens the image and file pickers from focusable composer buttons', async () => {
  vi.spyOn(chat, 'start').mockResolvedValue()
  chat.selected = { conversation: { conv_id: '90', conv_type: 1 }, settings: {} } as never
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({ render: () => h(NMessageProvider, null, { default: () => h(Shell) }) })
  try {
    app.mount(host)
    await nextTick()
    const imageButton = host.querySelector<HTMLButtonElement>('button[aria-label="发送图片"]')!
    const fileButton = host.querySelector<HTMLButtonElement>(
      'button[aria-label="发送文件、语音或视频"]',
    )!
    const inputs = host.querySelectorAll<HTMLInputElement>('.composer input[type="file"]')
    expect(inputs).toHaveLength(2)
    expect([...inputs].every((input) => input.hidden)).toBe(true)
    const chooseImage = vi.spyOn(inputs[0]!, 'click').mockImplementation(() => {})
    const chooseFile = vi.spyOn(inputs[1]!, 'click').mockImplementation(() => {})
    imageButton.click()
    fileButton.click()
    expect(chooseImage).toHaveBeenCalledOnce()
    expect(chooseFile).toHaveBeenCalledOnce()
  } finally {
    app.unmount()
    host.remove()
  }
})

it('keeps merged message details open when the virtual viewport recycles its source row', async () => {
  vi.spyOn(chat, 'start').mockResolvedValue()
  chat.selected = { conversation: { conv_id: '90', conv_type: 2 }, settings: {} } as never
  const source = {
    ...message('1'),
    sender_name: 'Original sender',
    sender_avatar: '',
    srv_ts: 1700000000000,
  }
  chat.history.records = [
    {
      ...message('7'),
      msg_type: 7,
      body: JSON.stringify({ title: 'Shared records', items: [source] }),
    },
  ]
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({ render: () => h(NMessageProvider, null, { default: () => h(Shell) }) })
  try {
    app.mount(host)
    await nextTick()
    const button = [...host.querySelectorAll<HTMLButtonElement>('button')].find((item) =>
      item.textContent?.includes('查看聊天记录'),
    )!
    button.click()
    await nextTick()
    await nextTick()
    expect(document.body.textContent).toContain('Shared records')
    const dialog = document.querySelector('.n-modal')
    expect(dialog).not.toBeNull()
    host.querySelector<HTMLButtonElement>('.test-recycle-rows')!.click()
    await nextTick()
    await nextTick()
    expect(document.querySelector('.n-modal')).toBe(dialog)
  } finally {
    app.unmount()
    host.remove()
  }
})

it.each(['contacts', 'mobile list', 'search', 'switch conversation'])(
  'syncs without marking hidden messages read during %s',
  async (scenario) => {
    const { server, request } = await setupMessages()
    await chat.loadHistory(true)
    const host = document.createElement('div')
    document.body.append(host)
    const app = createApp({ render: () => h(NMessageProvider, null, { default: () => h(Shell) }) })
    const reads = () => request.mock.calls.filter(([endpoint]) => endpoint === 'api/msg/mark_read')
    const { happyDOM } = window as typeof window & { happyDOM: DetachedWindowAPI }
    const width = window.innerWidth
    try {
      app.mount(host)
      await nextTick()
      if (scenario === 'mobile list') {
        happyDOM.setViewport({ width: 390 })
      } else if (scenario === 'search') {
        host.querySelector<HTMLButtonElement>('button[aria-label="搜索消息"]')!.click()
        await nextTick()
        const input = host.querySelector<HTMLInputElement>('.history-search input')!
        input.value = 'unmatched'
        input.dispatchEvent(new Event('input', { bubbles: true }))
      } else {
        host.querySelector<HTMLButtonElement>('.rail-button[aria-label="通讯录"]')!.click()
      }
      await nextTick()
      server.rows.push({ ...message('10'), sender_uid: '7' })
      server.event++
      await chat.sync(false)
      expect(chat.messages.at(-1)?.msg_seq).toBe('10')
      expect(reads()).toHaveLength(0)

      if (scenario === 'mobile list') {
        happyDOM.setViewport({ width })
      } else if (scenario === 'search') {
        host.querySelector<HTMLButtonElement>('.history-search button')!.click()
      } else {
        if (scenario === 'switch conversation') {
          server.rows.push({ ...message('12'), conv_id: '91', sender_uid: '7' })
          await chat.openConversation('91', 2, '另一个群聊')
        }
        host.querySelector<HTMLButtonElement>('.rail-button[aria-label="消息"]')!.click()
      }
      await vi.waitFor(() => expect(reads()).toHaveLength(1))
      expect(reads()[0]?.[1]).toMatchObject(
        scenario === 'switch conversation'
          ? { conv_id: '91', read_seq: '12' }
          : { conv_id: '90', read_seq: '10' },
      )
    } finally {
      app.unmount()
      host.remove()
      happyDOM.setViewport({ width })
    }
  },
)
