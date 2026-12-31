// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { NMessageProvider } from 'naive-ui'
import FriendNotifications from '../src/components/FriendNotifications.vue'
import { api } from '../src/api/client'
import { chat } from '../src/stores/chat'
import { notifications } from '../src/stores/notifications'
import { configureResources } from './helpers/app-config'

vi.mock('../src/components/VirtualCollection.vue', async () => {
  const { defineComponent, h } = await import('vue')
  return {
    default: defineComponent({
      props: { items: { type: Array, default: () => [] } },
      setup(props, { slots }) {
        return () =>
          h(
            'div',
            props.items.map((item) => slots.default?.({ item })),
          )
      },
    }),
  }
})
let dispose: (() => void) | undefined
beforeEach(async () => {
  await configureResources('http://127.0.0.1:8083/files')
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42', session_id: '1' } as never)
  vi.spyOn(chat, 'loadSocial').mockResolvedValue(undefined)
  vi.spyOn(chat, 'loadConversations').mockResolvedValue(undefined)
})
afterEach(() => {
  dispose?.()
  chat.reset()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
  localStorage.clear()
})
async function mount() {
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () => h(NMessageProvider, null, { default: () => h(FriendNotifications) }),
  })
  app.mount(host)
  dispose = () => app.unmount()
  await vi.waitFor(() => expect(host.textContent).toContain('你好，交个朋友'))
  return host
}
const received = {
  request_id: '7',
  sender_uid: '43',
  receiver_uid: '42',
  nickname: '申请人的昵称',
  avatar_small: 'sender-avatar.png',
  request_msg: '你好，交个朋友',
  status: 0,
  expires_ts: 0,
}
it('matches group notifications with pending/sent tabs, approval and refresh', async () => {
  let accepted = false
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint, query) => {
    if (endpoint === 'api/friend/accept_request') {
      accepted = true
      return {} as never
    }
    if (endpoint === 'api/friend/request_list') {
      const sent = (query as { sent: boolean }).sent
      return {
        items: sent
          ? [
              {
                ...received,
                request_id: '8',
                sender_uid: '42',
                receiver_uid: '44',
                nickname: '接收人的昵称',
                avatar_small: 'receiver-avatar.png',
                request_msg: '发出的好友申请',
                status: 1,
              },
            ]
          : accepted
            ? []
            : [received],
        has_more: false,
        next_id: '7',
      } as never
    }
    return {} as never
  })
  const host = await mount()
  expect(host.querySelector('.setting-row b')?.textContent?.trim()).toBe('申请人的昵称')
  expect(host.querySelector('.setting-row img')?.getAttribute('src')).toContain('sender-avatar.png')
  expect(request).toHaveBeenCalledWith(
    'api/friend/request_list',
    expect.objectContaining({ sent: false, pending: true }),
  )
  const agree = [...host.querySelectorAll('button')].find(
    (button) => button.textContent?.trim() === '同意',
  )!
  agree.click()
  await vi.waitFor(() =>
    expect(request).toHaveBeenCalledWith('api/friend/accept_request', { request_id: '7' }),
  )
  await vi.waitFor(() => expect(chat.loadConversations).toHaveBeenCalledOnce())
  expect(notifications.friendPending).toBe(false)
  const sentTab = [...host.querySelectorAll('.n-tabs-tab')].find((tab) =>
    tab.textContent?.includes('我发出的申请'),
  )!
  sentTab.dispatchEvent(new MouseEvent('click', { bubbles: true }))
  await nextTick()
  await vi.waitFor(() => expect(host.textContent).toContain('已同意'))
  expect(host.textContent).toContain('发出的好友申请')
  expect(host.querySelector('.setting-row b')?.textContent?.trim()).toBe('接收人的昵称')
  expect(host.querySelector('.setting-row img')?.getAttribute('src')).toContain(
    'receiver-avatar.png',
  )
  expect(request).toHaveBeenCalledWith(
    'api/friend/request_list',
    expect.objectContaining({ sent: true, pending: false }),
  )
  const refresh = [...host.querySelectorAll('button')].find(
    (button) => button.textContent?.trim() === '刷新',
  )!
  const revision = notifications.friendRevision
  refresh.click()
  await vi.waitFor(() => expect(notifications.friendRevision).toBeGreaterThan(revision))
})
it('disables both actions during submission and ignores late results after leaving', async () => {
  let finish!: (value: never) => void
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/friend/reject_request')
      return (await new Promise((resolve) => {
        finish = resolve
      })) as never
    return { items: [received], has_more: false, next_id: '7' } as never
  })
  const host = await mount()
  const buttons = [...host.querySelectorAll('button')].filter((button) =>
    ['同意', '拒绝'].includes(button.textContent?.trim() || ''),
  )
  buttons.find((button) => button.textContent?.trim() === '拒绝')!.click()
  await nextTick()
  expect(buttons.every((button) => button.disabled)).toBe(true)
  buttons.find((button) => button.textContent?.trim() === '拒绝')!.click()
  expect(
    request.mock.calls.filter(([endpoint]) => endpoint === 'api/friend/reject_request'),
  ).toHaveLength(1)
  dispose?.()
  dispose = undefined
  finish({} as never)
  await nextTick()
  await nextTick()
  expect(chat.loadSocial).not.toHaveBeenCalled()
  expect(chat.loadConversations).not.toHaveBeenCalled()
})
