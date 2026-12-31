// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { NMessageProvider } from 'naive-ui'
import Shell from '../src/views/Shell.vue'
import { chat } from '../src/stores/chat'
import { api } from '../src/api/client'
import { actionDialog, closeAction, submitAction } from '../src/composables/actions'

vi.mock('../src/api/connection', () => ({
  ChatConnection: class {
    state = { status: 'online' }
    start() {}
    stop() {}
  },
}))
let unmount: () => void
let host: HTMLElement
beforeEach(() => {
  chat.authenticated = true
  chat.profile = { uid: '42', nickname: 'Tester' } as never
  vi.spyOn(chat, 'loadSocial').mockResolvedValue(undefined)
  vi.spyOn(chat, 'refreshConversations').mockResolvedValue(undefined)
  vi.spyOn(chat, 'openConversation')
  vi.spyOn(chat, 'loadHistory').mockResolvedValue(undefined)
  host = document.createElement('div')
  document.body.append(host)
  const app = createApp({ render: () => h(NMessageProvider, null, { default: () => h(Shell) }) })
  app.mount(host)
  unmount = () => app.unmount()
})
afterEach(() => {
  unmount()
  closeAction()
  chat.reset()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})
async function openFromMenu(option = '发起群聊') {
  host.querySelector<HTMLButtonElement>('button[aria-label="新建聊天"]')!.click()
  await vi.waitFor(() => {
    expect(
      [...document.querySelectorAll('.n-dropdown-option-body')].some((item) =>
        item.textContent?.includes(option),
      ),
    ).toBe(true)
  })
  ;[...document.querySelectorAll<HTMLElement>('.n-dropdown-option-body')]
    .find((item) => item.textContent?.includes(option))!
    .click()
  await nextTick()
}
it('opens contact discovery from the add menu on first visit and after using other tabs', async () => {
  await openFromMenu('添加好友 / 群')
  const panel = host.querySelector<HTMLElement>('.contacts-workspace')!
  expect(panel.style.display).not.toBe('none')
  expect(panel.querySelector('.n-tabs-tab--active')?.textContent).toBe('添加朋友 / 群')
  expect(panel.querySelector('.discovery-search')).not.toBeNull()

  ;[...panel.querySelectorAll<HTMLElement>('.n-tabs-tab')]
    .find((tab) => tab.textContent?.includes('好友'))!
    .click()
  await nextTick()
  host.querySelector<HTMLButtonElement>('button[aria-label="消息"]')!.click()
  await nextTick()
  await openFromMenu('添加好友 / 群')
  expect(panel.style.display).not.toBe('none')
  expect(panel.querySelector('.n-tabs-tab--active')?.textContent).toBe('添加朋友 / 群')
})

it('selects all ten thousand friends and submits their exact IDs', async () => {
  const ids = Array.from({ length: 10000 }, (_, i) => String(9007199254740993n + BigInt(i)))
  chat.friends = ids.map((friend_uid) => ({ friend_uid, nickname: friend_uid })) as never
  const request = vi.spyOn(api, 'call').mockResolvedValue({
    conversation: { conv_id: '90', conv_name: 'All' },
    queued_member_count: 10000,
  } as never)
  await openFromMenu()
  actionDialog.values.member_uids = [ids[0]]
  const selectAll = [...document.querySelectorAll<HTMLButtonElement>('.n-modal button')].find(
    (button) => button.textContent?.trim() === '全选',
  )!
  selectAll.click()
  await nextTick()
  expect(actionDialog.values.member_uids).toEqual(ids)
  selectAll.click()
  expect(actionDialog.values.member_uids).toEqual(ids)
  actionDialog.values.conv_name = 'All'
  expect(await submitAction()).toBe(true)
  expect(request).toHaveBeenCalledWith('api/group/create', { conv_name: 'All', member_uids: ids })
})

it('disables select all without friends and while submitting', async () => {
  chat.friends = []
  await openFromMenu()
  const selectAll = [...document.querySelectorAll<HTMLButtonElement>('.n-modal button')].find(
    (button) => button.textContent?.trim() === '全选',
  )!
  expect(selectAll.disabled).toBe(true)
  chat.friends = [{ friend_uid: '43' }] as never
  await nextTick()
  expect(selectAll.disabled).toBe(false)
  actionDialog.busy = true
  await nextTick()
  expect(selectAll.disabled).toBe(true)
})

it('opens the create form directly from the message menu and validates the group name', async () => {
  const request = vi.spyOn(api, 'call')
  await openFromMenu()
  expect(actionDialog.show).toBe(true)
  expect(document.querySelector('.n-modal')?.textContent).toContain('群聊名称')
  expect(document.querySelector('.n-modal')?.textContent).toContain('邀请好友')
  expect(document.querySelector('.n-modal')?.textContent).toContain('创建群聊')
  await submitAction()
  expect(actionDialog.error).toBe('请填写群聊名称')
  expect(request).not.toHaveBeenCalled()
})
it('creates a group, refreshes its list entry and opens its conversation', async () => {
  const request = vi.spyOn(api, 'call').mockResolvedValue({
    conversation: { conv_id: '9007199254740993', conv_name: 'Weekend', avatar: '' },
    queued_member_count: 1,
  } as never)
  await openFromMenu()
  actionDialog.values.conv_name = 'Weekend'
  actionDialog.values.about = 'Plans'
  actionDialog.values.member_uids = ['9007199254740995']
  expect(await submitAction()).toBe(true)
  expect(request).toHaveBeenCalledWith('api/group/create', {
    conv_name: 'Weekend',
    about: 'Plans',
    member_uids: ['9007199254740995'],
  })
  expect(chat.refreshConversations).toHaveBeenCalledWith(['9007199254740993'])
  expect(chat.openConversation).toHaveBeenCalledWith('9007199254740993', 2, 'Weekend', '')
  await nextTick()
  expect(host.querySelector('.app-shell')?.classList.contains('mobile-chat')).toBe(true)
  expect(actionDialog.show).toBe(false)
})
it('returns to mobile navigation after dissolving the current group', async () => {
  const conversation = { conv_id: '90', conv_type: 2, conv_name: 'Weekend' }
  vi.spyOn(chat, 'refreshGroup').mockResolvedValue(conversation as never)
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/create') return { conversation } as never
    if (endpoint === 'api/group/self_detail') return { member_status: 0, role: 2 } as never
    return {} as never
  })
  await openFromMenu()
  actionDialog.values.conv_name = conversation.conv_name
  await submitAction()
  await nextTick()
  expect(host.querySelector('.mobile-chat')).not.toBeNull()
  host.querySelector<HTMLButtonElement>('button[aria-label="聊天信息"]')!.click()
  const dissolve = () =>
    [...document.querySelectorAll<HTMLButtonElement>('.n-drawer button')].find(
      (button) => button.textContent?.trim() === '解散群聊',
    )
  await vi.waitFor(() => expect(dissolve()).toBeDefined())
  dissolve()!.click()
  await submitAction()
  await nextTick()
  expect(request).toHaveBeenCalledWith('api/group/dissolve', { conv_id: '90' })
  expect(chat.selected).toBeNull()
  expect(host.querySelector('.mobile-chat')).toBeNull()
})

it('keeps the create form and entered values when the server rejects creation', async () => {
  vi.spyOn(api, 'call').mockRejectedValue(new Error('Cannot create group'))
  await openFromMenu()
  actionDialog.values.conv_name = 'Weekend'
  expect(await submitAction()).toBe(false)
  expect(actionDialog.show).toBe(true)
  expect(actionDialog.error).toBe('Cannot create group')
  expect(actionDialog.values.conv_name).toBe('Weekend')
  expect(chat.openConversation).not.toHaveBeenCalled()
})

it('opens the same create form from the contacts group list', async () => {
  host.querySelector<HTMLButtonElement>('button[aria-label="通讯录"]')!.click()
  await nextTick()
  ;[...host.querySelectorAll<HTMLElement>('.n-tabs-tab')]
    .find((tab) => tab.textContent?.includes('群聊'))!
    .click()
  await nextTick()
  ;[...host.querySelectorAll<HTMLButtonElement>('button')]
    .find((button) => button.textContent?.trim() === '发起群聊')!
    .click()
  await nextTick()
  expect(actionDialog.show).toBe(true)
  expect(actionDialog.action?.submitLabel).toBe('创建群聊')
})

it('does not leave a successful create form retryable when list refresh fails', async () => {
  const request = vi.spyOn(api, 'call').mockResolvedValue({
    conversation: { conv_id: '90', conv_name: 'Weekend' },
    queued_member_count: 0,
  } as never)
  vi.mocked(chat.loadSocial).mockRejectedValueOnce(new Error('offline'))
  await openFromMenu()
  actionDialog.values.conv_name = 'Weekend'
  expect(await submitAction()).toBe(true)
  expect(actionDialog.show).toBe(false)
  expect(chat.openConversation).toHaveBeenCalledWith('90', 2, 'Weekend', undefined)
  expect(request).toHaveBeenCalledTimes(1)
})

it('queries the unread total on demand without changing the local per-conversation counts', async () => {
  chat.unread = '3'
  const request = vi
    .spyOn(api, 'call')
    .mockResolvedValue({ unread_count: '9007199254740993' } as never)
  ;[...host.querySelectorAll<HTMLButtonElement>('button')]
    .find((button) => button.textContent?.trim() === '未读总数')!
    .click()
  await vi.waitFor(() => expect(actionDialog.show).toBe(true))
  expect(request).toHaveBeenCalledWith('api/conversation/unread_count')
  expect(actionDialog.action?.description).toContain('9007199254740993')
  expect(chat.unread).toBe('3')
})

it('coalesces repeated unread queries while the first request is pending', async () => {
  let finish!: (value: never) => void
  const request = vi
    .spyOn(api, 'call')
    .mockImplementationOnce(() => new Promise((resolve) => (finish = resolve)))
  const button = [...host.querySelectorAll<HTMLButtonElement>('button')].find(
    (button) => button.textContent?.trim() === '未读总数',
  )!
  button.click()
  button.click()
  expect(request).toHaveBeenCalledTimes(1)
  finish({ unread_count: '0' } as never)
  await vi.waitFor(() => expect(actionDialog.show).toBe(true))
})

it.each([
  ['更多会话操作', '置顶会话'],
  ['更多会话操作', '消息调试'],
  ['更多消息类型', '分享链接'],
])('opens %s from its button without requiring hover', async (label, option) => {
  chat.selected = {
    conversation: { conv_id: '90', conv_type: 2, conv_name: 'Menu test' },
    settings: { conv_id: '90', conv_type: 2 },
    unread_count: 0,
    title: 'Menu test',
  } as never
  await nextTick()
  host.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!.click()
  await vi.waitFor(() => {
    expect(
      [...document.querySelectorAll('.n-dropdown-option-body')].some((item) =>
        item.textContent?.includes(option),
      ),
    ).toBe(true)
  })
})

it('opens message audit only after choosing it from the conversation menu', async () => {
  chat.selected = {
    conversation: { conv_id: '90', conv_type: 1, conv_name: 'Menu test' },
    settings: { conv_id: '90', conv_type: 1 },
    unread_count: 0,
    title: 'Menu test',
  } as never
  await nextTick()
  expect(document.body.textContent).not.toContain('同步并检查')
  host.querySelector<HTMLButtonElement>('button[aria-label="更多会话操作"]')!.click()
  await vi.waitFor(() => {
    expect(
      [...document.querySelectorAll('.n-dropdown-option-body')].some((item) =>
        item.textContent?.includes('消息调试'),
      ),
    ).toBe(true)
  })
  const audit = [...document.querySelectorAll<HTMLElement>('.n-dropdown-option-body')].find(
    (item) => item.textContent?.includes('消息调试'),
  )!
  audit.click()
  await vi.waitFor(() => expect(document.body.textContent).toContain('同步并检查'))
})
