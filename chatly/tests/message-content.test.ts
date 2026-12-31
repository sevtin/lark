// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref } from 'vue'
import { NMessageProvider } from 'naive-ui'
import MessageContent from '../src/components/MessageContent.vue'
import ForwardRecordDialog from '../src/components/ForwardRecordDialog.vue'
import { configureResources } from './helpers/app-config'
import { api } from '../src/api/client'
import { timeLabel } from '../src/models/chat'
import type { Message } from '../src/models/chat'

vi.mock('../src/components/VirtualCollection.vue', () => ({
  default: defineComponent({
    props: ['items'],
    setup(props, { slots }) {
      return () =>
        h(
          'div',
          (props.items || []).map((item: Message) => slots.default?.({ item })),
        )
    },
  }),
}))
let unmount: (() => void) | undefined
afterEach(() => {
  unmount?.()
  vi.restoreAllMocks()
  localStorage.clear()
  document.body.innerHTML = ''
})
const video = (resource: string, poster: string) =>
  ({
    msg_type: 4,
    status: 0,
    body: JSON.stringify({
      source: { resource_id: resource },
      cover: { object: { resource_id: poster } },
    }),
  }) as Message
async function setup() {
  const message = ref(video('a', 'cover-a'))
  const forwardRecord = ref<Message | null>(null)
  await configureResources('https://example.com/files')
  const request = vi.spyOn(api, 'call')
  const container = document.createElement('div')
  document.body.append(container)
  const app = createApp({
    render: () =>
      h(NMessageProvider, null, {
        default: () => [
          h(MessageContent, {
            message: message.value,
            onInspectForward: (source: Message) => {
              forwardRecord.value = source
            },
          }),
          h(ForwardRecordDialog, { message: forwardRecord.value }),
        ],
      }),
  })
  app.mount(container)
  unmount = () => app.unmount()
  return { message, request, container }
}

it('joins the current media and cover IDs without extra API requests', async () => {
  const { message, request, container } = await setup()
  expect(container.querySelector('video')?.getAttribute('src')).toBe('https://example.com/files/a')
  message.value = video('b.mp4', 'cover.png')
  await nextTick()
  expect(container.querySelector('video')?.getAttribute('src')).toBe(
    'https://example.com/files/b.mp4',
  )
  expect(container.querySelector('video')?.getAttribute('poster')).toBe(
    'https://example.com/files/cover.png',
  )
  expect(request).not.toHaveBeenCalled()
})

it('rejects resource IDs that try to escape the configured address', async () => {
  const { message, container } = await setup()
  message.value = video('../secret', 'poster')
  await nextTick()
  expect(container.textContent).toContain('资源地址不可用')
  expect(container.querySelector('video')).toBeNull()
})

it('keeps contact card title, description and type in a structured card', async () => {
  const { message, container } = await setup()
  message.value = {
    msg_type: 8,
    status: 0,
    body: JSON.stringify({
      card_type: 1,
      target_id: '9007199254740993',
      display_name: '开发用户00002',
      description: '负责产品设计',
    }),
  } as Message
  await nextTick()
  const card = container.querySelector('.contact-message-card')!
  expect(card.querySelector('.contact-card-main b')?.textContent).toBe('开发用户00002')
  expect(card.querySelector('.contact-card-description')?.textContent).toBe('负责产品设计')
  expect(card.querySelector('small')?.textContent).toBe('个人名片')
  message.value = {
    ...message.value,
    body: JSON.stringify({ card_type: 2, target_id: '42', display_name: '项目群' }),
  }
  await nextTick()
  expect(card.querySelector('.contact-card-description')).toBeNull()
  expect(card.querySelector('small')?.textContent).toBe('群聊名片')
})

it.each([
  [2, 'img'],
  [3, 'audio'],
  [4, 'video'],
] as const)(
  'recovers from a failed %s resource and resets on message change',
  async (type, tag) => {
    const { container, message, request } = await setup()
    message.value = { ...video('a', 'cover'), msg_type: type }
    await nextTick()
    const media = container.querySelector(tag)!
    media.dispatchEvent(new Event('error'))
    await nextTick()
    expect(container.textContent).toContain('资源加载失败')
    expect(container.querySelector(tag)).toBeNull()
    container.querySelector('button')!.click()
    await nextTick()
    const retried = container.querySelector(tag)!
    expect(retried).not.toBe(media)
    expect(retried.getAttribute('src')).toBe('https://example.com/files/a')
    retried.dispatchEvent(new Event('error'))
    await nextTick()
    message.value = video('b', 'poster')
    await nextTick()
    expect(container.textContent).not.toContain('资源加载失败')
    expect(container.querySelector('video')?.getAttribute('src')).toBe(
      'https://example.com/files/b',
    )
    expect(request).not.toHaveBeenCalled()
  },
)

it('shows original sender avatar name timestamp and ordinary content in merged details', async () => {
  const { message, container, request } = await setup()
  const original = {
    conv_id: '9',
    msg_seq: '3',
    srv_msg_id: '100',
    msg_type: 1,
    status: 0,
    sender_name: 'Original Alice',
    sender_avatar: 'alice-avatar',
    srv_ts: 1700000000000,
    body: JSON.stringify({ content: 'original message' }),
  } as Message
  message.value = {
    ...original,
    msg_type: 7,
    body: JSON.stringify({ title: 'records', items: [original] }),
  }
  await nextTick()
  const button = [...container.querySelectorAll<HTMLButtonElement>('button')].find((item) =>
    item.textContent?.includes('查看聊天记录'),
  )!
  button.click()
  await nextTick()
  await nextTick()
  expect(document.querySelector('.forward-author')?.textContent).toContain('Original Alice')
  expect(document.querySelector('.forward-author time')?.textContent).toBe(
    timeLabel(original.srv_ts, true),
  )
  expect(document.querySelector('.forward-author img')?.getAttribute('src')).toBe(
    'https://example.com/files/alice-avatar',
  )
  expect(document.querySelector('.forward-detail')?.textContent).toContain('original message')
  expect(request).not.toHaveBeenCalled()
})
