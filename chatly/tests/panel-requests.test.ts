// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { NMessageProvider } from 'naive-ui'
import ContactsPanel from '../src/components/ContactsPanel.vue'
import SettingsPanel from '../src/components/SettingsPanel.vue'
import { api } from '../src/api/client'
import { chat } from '../src/stores/chat'
import { closeAction, submitAction } from '../src/composables/actions'
import { notifications } from '../src/stores/notifications'

let dispose: (() => void) | undefined
async function mount(view: any, name: string) {
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({ render: () => h(NMessageProvider, null, { default: () => h(view) }) })
  app.mount(host)
  dispose = () => {
    app.unmount()
    host.remove()
  }
  await nextTick()
  return [...host.querySelectorAll('*')]
    .map((el) => (el as any).__vueParentComponent)
    .find((c) => c?.type.__name === name).setupState as any
}
afterEach(() => {
  dispose?.()
  closeAction()
  chat.reset()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

it('refreshes accepted friend search requests immediately', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
  const social = vi.spyOn(chat, 'loadSocial').mockResolvedValue()
  const conversations = vi.spyOn(chat, 'loadConversations').mockResolvedValue()
  vi.spyOn(notifications, 'refresh').mockResolvedValue()
  vi.spyOn(api, 'call').mockResolvedValue({ status: 1 } as never)
  const vm = await mount(ContactsPanel, 'ContactsPanel')
  vm.result = { uid: '20', is_friend: false }
  vm.request('20')
  expect(await submitAction()).toBe(true)
  expect(social).toHaveBeenCalledOnce()
  expect(conversations).toHaveBeenCalledOnce()
  expect(vm.result.is_friend).toBe(true)
})

it('retains the original search source while a friend application form is open', async () => {
  vi.spyOn(notifications, 'refresh').mockResolvedValue()
  const calls = vi.spyOn(api, 'call').mockResolvedValue({ status: 0 } as never)
  const vm = await mount(ContactsPanel, 'ContactsPanel')
  vm.searchMode = 'phone'
  vm.request('20')
  vm.searchMode = 'account'
  expect(await submitAction()).toBe(true)
  expect(calls).toHaveBeenCalledWith(
    'api/friend/send_request',
    expect.objectContaining({ source: 2 }),
  )
})

it('ignores a late user search after changing to a group search', async () => {
  let finish!: (value: never) => void
  vi.spyOn(api, 'call')
    .mockImplementationOnce(() => new Promise((resolve) => (finish = resolve)))
    .mockResolvedValue({ items: [{ conv_id: '90' }], has_more: false } as never)
  const vm = await mount(ContactsPanel, 'ContactsPanel')
  vm.search = 'old-account'
  const old = vm.find()
  vm.searchMode = 'group'
  vm.search = 'new-group'
  await nextTick()
  await vm.find()
  finish({ uid: '42', nickname: 'old user' } as never)
  await old
  expect(vm.result.items[0].conv_id).toBe('90')
  expect(vm.result.uid).toBeUndefined()
})

it('coalesces load-more clicks and ignores a stale group page after a new search', async () => {
  let finish!: (value: never) => void
  const request = vi
    .spyOn(api, 'call')
    .mockResolvedValueOnce({ items: [{ conv_id: '1' }], has_more: true, next_id: '1' } as never)
    .mockImplementationOnce(() => new Promise((resolve) => (finish = resolve)))
    .mockResolvedValue({ items: [{ conv_id: '90' }], has_more: false, next_id: '90' } as never)
  const vm = await mount(ContactsPanel, 'ContactsPanel')
  vm.searchMode = 'group'
  vm.search = 'first'
  await nextTick()
  await vm.find()
  const more = vm.find(true)
  const repeated = vm.find(true)
  expect(request).toHaveBeenCalledTimes(2)
  vm.search = 'second'
  await nextTick()
  await vm.find()
  finish({ items: [{ conv_id: '2' }], has_more: false, next_id: '2' } as never)
  await Promise.all([more, repeated])
  expect(vm.result.items.map((item: any) => item.conv_id)).toEqual(['90'])
})

it('clears a settings load error after a successful retry', async () => {
  vi.spyOn(api, 'call').mockRejectedValue(new Error('offline'))
  const vm = await mount(SettingsPanel, 'SettingsPanel')
  await vi.waitFor(() => expect(vm.error).toBe('offline'))
  vi.mocked(api.call).mockImplementation(
    async (endpoint) =>
      (endpoint === 'api/user/config' ? { notify_preview: false } : { devices: [] }) as never,
  )
  await vm.load()
  expect(vm.error).toBe('')
  expect(vm.config.notify_preview).toBe(false)
})

it('does not let an old settings load overwrite a completed config update', async () => {
  let finish!: (value: never) => void
  vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/user/config') return new Promise((resolve) => (finish = resolve)) as never
    return { devices: [] } as never
  })
  const vm = await mount(SettingsPanel, 'SettingsPanel')
  await vi.waitFor(() => expect(finish).toBeTypeOf('function'))
  vi.mocked(api.call).mockImplementation(
    async (endpoint) => (endpoint === 'api/user/config' ? { notify_preview: false } : {}) as never,
  )
  await vm.setConfig('notify_preview', false)
  finish({ notify_preview: true } as never)
  await new Promise((resolve) => setTimeout(resolve, 0))
  expect(vm.config.notify_preview).toBe(false)
})

it('refreshes the deleted friend conversation by ID without waiting for the sync index', async () => {
  const { chat } = await import('../src/stores/chat')
  const { actionDialog, closeAction, submitAction } = await import('../src/composables/actions')
  const request = vi.spyOn(api, 'call').mockResolvedValue({} as never)
  const social = vi.spyOn(chat, 'loadSocial').mockResolvedValue(undefined)
  const refresh = vi.spyOn(chat, 'refreshConversations').mockResolvedValue(undefined)
  const sync = vi.spyOn(chat, 'loadConversations').mockResolvedValue(undefined)
  const vm = await mount(ContactsPanel, 'ContactsPanel')
  vm.friendAction({ friend_uid: '42', conv_id: '9007199254740993' }, false)
  expect(actionDialog.show).toBe(true)
  try {
    expect(await submitAction()).toBe(true)
    expect(request).toHaveBeenCalledWith('api/friend/delete', { target_uid: '42' })
    expect(social).toHaveBeenCalledOnce()
    expect(refresh).toHaveBeenCalledWith(['9007199254740993'])
    expect(sync).not.toHaveBeenCalled()
  } finally {
    closeAction()
  }
})

it('allows a deleted friend blocked by the peer to submit a recovery request from search', async () => {
  const { actionDialog, closeAction, submitAction } = await import('../src/composables/actions')
  const { notifications } = await import('../src/stores/notifications')
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
  vi.spyOn(notifications, 'refresh').mockResolvedValue(undefined)
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/user/search')
      return {
        uid: '20',
        account_id: 'friend020',
        nickname: '好友A',
        is_friend: false,
        blocked: false,
        blocked_by: true,
      } as never
    if (endpoint === 'api/friend/send_request') return { status: 0 } as never
    throw new Error('unexpected request ' + endpoint)
  })
  const vm = await mount(ContactsPanel, 'ContactsPanel')
  vm.tab = 'discover'
  vm.search = 'friend020'
  await nextTick()
  await vm.find()
  await nextTick()
  const button = [...document.querySelectorAll<HTMLButtonElement>('button')].find(
    (item) => item.textContent?.trim() === '申请恢复好友',
  )
  expect(button).toBeTruthy()
  button!.click()
  expect(actionDialog.show).toBe(true)
  actionDialog.values.request_msg = '申请恢复好友'
  try {
    expect(await submitAction()).toBe(true)
    expect(request).toHaveBeenCalledWith('api/friend/send_request', {
      target_uid: '20',
      source: 1,
      request_msg: '申请恢复好友',
    })
    vm.result = { ...vm.result, blocked: true }
    await nextTick()
    expect(document.body.textContent).toContain('已加入黑名单')
    expect(
      [...document.querySelectorAll('button')].some(
        (item) => item.textContent?.trim() === '申请恢复好友',
      ),
    ).toBe(false)
    vm.result = { ...vm.result, blocked: false, is_friend: true }
    await nextTick()
    expect(document.body.textContent).toContain('已是好友')
    expect(
      [...document.querySelectorAll('button')].some(
        (item) => item.textContent?.trim() === '申请恢复好友',
      ),
    ).toBe(false)
  } finally {
    closeAction()
  }
})
