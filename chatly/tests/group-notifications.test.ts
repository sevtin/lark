// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { NMessageProvider } from 'naive-ui'
import GroupNotifications from '../src/components/GroupNotifications.vue'
import { api } from '../src/api/client'
import { notifications } from '../src/stores/notifications'
import { chat } from '../src/stores/chat'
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
})
afterEach(() => {
  dispose?.()
  chat.reset()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
  localStorage.clear()
})
it('shows approvable and sent requests and submits the row group identity', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42', session_id: '1' } as never)
  vi.spyOn(chat, 'loadSocial').mockResolvedValue(undefined)
  let approved = false
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint, query) => {
    if (endpoint === 'api/group/accept_request') {
      approved = true
      return {} as never
    }
    if (endpoint === 'api/group/request_list') {
      const sent = (query as { sent: boolean }).sent
      return {
        items:
          !sent && approved
            ? []
            : [
                {
                  request_id: sent ? '8' : '7',
                  conv_id: sent ? '91' : '90',
                  applicant_uid: sent ? '42' : '43',
                  nickname: sent ? '本人的昵称' : '入群申请人',
                  avatar_small: sent ? 'self-avatar.png' : 'applicant-avatar.png',
                  request_msg: sent ? '我申请加入' : '请让我加入',
                  status: 0,
                  expires_ts: 0,
                },
              ],
        has_more: false,
        next_id: '7',
      } as never
    }
    return {} as never
  })
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () => h(NMessageProvider, null, { default: () => h(GroupNotifications) }),
  })
  app.mount(host)
  dispose = () => app.unmount()
  await vi.waitFor(() => expect(host.textContent).toContain('请让我加入'))
  expect(host.querySelector('.setting-row b')?.textContent?.trim()).toBe('入群申请人')
  expect(host.textContent).toContain('群 90')
  expect(host.querySelector('.setting-row img')?.getAttribute('src')).toContain(
    'applicant-avatar.png',
  )
  const accept = [...host.querySelectorAll('button')].find(
    (button) => button.textContent?.trim() === '同意',
  )!
  accept.click()
  await vi.waitFor(() =>
    expect(request).toHaveBeenCalledWith('api/group/accept_request', {
      conv_id: '90',
      request_id: '7',
    }),
  )
  await vi.waitFor(() => expect(notifications.groupPending).toBe(false))
  const sentTab = [...host.querySelectorAll('.n-tabs-tab')].find((tab) =>
    tab.textContent?.includes('我发出的申请'),
  )!
  sentTab.dispatchEvent(new MouseEvent('click', { bubbles: true }))
  await nextTick()
  await vi.waitFor(() => expect(host.textContent).toContain('我申请加入'))
  expect(host.querySelector('.setting-row b')?.textContent?.trim()).toBe('本人的昵称')
  expect(host.textContent).toContain('群 91')
  expect(host.querySelector('.setting-row img')?.getAttribute('src')).toContain('self-avatar.png')
  expect(request).toHaveBeenCalledWith(
    'api/group/request_list',
    expect.objectContaining({ conv_id: '0', sent: true }),
  )
})
