// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, nextTick } from 'vue'
import ContactCardDialog from '../src/components/ContactCardDialog.vue'
import { ContactCardType } from '../src/models/contact'
import { api } from '../src/api/client'
import { chat } from '../src/stores/chat'
import { notifications } from '../src/stores/notifications'
const stops: (() => void)[] = []
afterEach(() => {
  for (const stop of stops.splice(0)) stop()
  vi.restoreAllMocks()
  sessionStorage.clear()
  document.body.innerHTML = ''
})
const profile = {
  uid: '20',
  nickname: '小林',
  account_id: 'xiaolin',
  bio: '你好',
  avatar_small: '',
}
const friend = {
  friend_uid: '20',
  conv_id: '90',
  remark: '林同学',
  profile,
  blocked: false,
  blocked_by: false,
}
function prepare() {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42', session_id: '100' } as never)
  vi.spyOn(chat, 'decorate').mockImplementation(() => {})
  vi.spyOn(chat, 'loadSocial').mockResolvedValue()
  vi.spyOn(notifications, 'refresh').mockResolvedValue()
}
function mount(type: ContactCardType, id = '20') {
  const host = document.createElement('div')
  document.body.append(host)
  const chatEvent = vi.fn(),
    groupEvent = vi.fn(),
    changed = vi.fn()
  const app = createApp(ContactCardDialog, {
    id,
    type,
    onChat: chatEvent,
    onGroup: groupEvent,
    onChanged: changed,
  })
  const vm = (app.mount(host) as any).$.setupState
  const stop = () => app.unmount()
  stops.push(stop)
  return { vm, chatEvent, groupEvent, changed, stop }
}
it.each(['删除好友', '加入黑名单'])('keeps %s confirmation buttons in the modal focus scope', async (label) => {
  prepare()
  vi.spyOn(api, 'call').mockImplementation(async (endpoint) =>
    endpoint === 'api/friend/relation'
      ? ({ is_friend: true } as never)
      : (friend as never),
  )
  const { vm } = mount(ContactCardType.Person)
  await vi.waitFor(() => expect(vm.loading).toBe(false))
  const trigger = [...document.querySelectorAll('button')].find(
    (button) => button.textContent?.trim() === label,
  )!
  trigger.click()
  await vi.waitFor(() => expect(document.querySelector('.n-popconfirm__action')).not.toBeNull())
  const cancel = document.querySelector<HTMLButtonElement>('.n-popconfirm__action button')!
  cancel.focus()
  expect(document.activeElement).toBe(cancel)
  const confirm = document.querySelectorAll<HTMLButtonElement>('.n-popconfirm__action button')[1]!
  confirm.focus()
  expect(document.activeElement).toBe(confirm)
  cancel.click()
  await nextTick()
  expect(document.body.textContent).toContain('个人名片')
})
it.each([
  ['self', '42', { is_friend: false }, '这是你自己的名片', '添加好友'],
  ['friend', '20', { is_friend: true }, '发消息', '添加好友'],
  ['stranger', '20', { is_friend: false }, '添加好友', '设置备注'],
  ['blocked stranger', '20', { is_friend: false, blocked: true }, '移出黑名单', '添加好友'],
  ['blocked by', '20', { is_friend: false, blocked_by: true }, '申请恢复好友', '设置备注'],
  ['blocked friend', '20', { is_friend: true, blocked: true }, '移出黑名单', '发消息'],
  ['friend blocked by peer', '20', { is_friend: true, blocked_by: true }, '发消息', '添加好友'],
  [
    'mutually blocked friends',
    '20',
    { is_friend: true, blocked: true, blocked_by: true },
    '移出黑名单',
    '发消息',
  ],
] as const)('renders the personal card for %s', async (_, id, relation, visible, hidden) => {
  prepare()
  const calls = vi.spyOn(api, 'call').mockImplementation(async (endpoint) =>
    endpoint === 'api/user/detail'
      ? ({ ...profile, uid: id } as never)
      : endpoint === 'api/friend/relation'
        ? (relation as never)
        : ({
            ...friend,
            blocked: (relation as { blocked?: boolean }).blocked || false,
            blocked_by: (relation as { blocked_by?: boolean }).blocked_by || false,
          } as never),
  )
  const { vm, chatEvent } = mount(ContactCardType.Person, id)
  await vi.waitFor(() => expect(vm.loading).toBe(false))
  expect(document.body.textContent).toContain(visible)
  expect(
    [...document.querySelectorAll('button')].map((button) => button.textContent?.trim()),
  ).not.toContain(hidden)
  if (
    (relation as { is_friend?: boolean }).is_friend &&
    (relation as { blocked?: boolean }).blocked
  ) {
    const buttons = [...document.querySelectorAll('button')].map((button) =>
      button.textContent?.trim(),
    )
    expect(buttons).not.toContain('查看聊天记录')
    expect(buttons).not.toContain('添加好友')
    await vm.startChat()
    expect(calls.mock.calls.some(([name]) => name === 'api/friend/open_conversation')).toBe(false)
  }
  if (
    (relation as { is_friend?: boolean }).is_friend &&
    (relation as { blocked_by?: boolean }).blocked_by &&
    !(relation as { blocked?: boolean }).blocked
  ) {
    await vm.startChat()
    expect(calls).toHaveBeenCalledWith('api/friend/open_conversation', { target_uid: id })
    expect(chatEvent).toHaveBeenCalledWith(expect.objectContaining({ id: '90', type: 1 }))
  }
  if (id === '42')
    expect(calls.mock.calls.some(([name]) => name === 'api/friend/relation')).toBe(false)
  else expect(calls.mock.calls.some(([name]) => name === 'api/user/detail')).toBe(false)
})
it.each(['block', 'unblock'] as const)(
  'refreshes the affected conversation after %s from the card',
  async (action) => {
    prepare()
    let blocked = action === 'unblock'
    const refresh = vi.spyOn(chat, 'refreshConversations').mockResolvedValue()
    vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
      if (endpoint === 'api/user/detail') return profile as never
      if (endpoint === 'api/friend/detail') return { ...friend, blocked } as never
      if (endpoint === 'api/friend/relation') return { is_friend: true, blocked } as never
      if (endpoint === `api/friend/${action}`) {
        blocked = action === 'block'
        return {} as never
      }
      throw new Error('unexpected ' + endpoint)
    })
    const { vm, changed } = mount(ContactCardType.Person)
    await vi.waitFor(() => expect(vm.loading).toBe(false))
    await vm.changeRelation(action)
    expect(changed).toHaveBeenCalledOnce()
    expect(refresh).toHaveBeenCalledWith(['90'])
    expect(vm.relation.blocked).toBe(action === 'block')
    if (action === 'block') {
      expect(document.body.textContent).toContain('双方暂时无法发送私聊消息')
      expect(document.body.textContent).toContain('移出黑名单')
    }
  },
)
it.each([
  ['ordinary', true, 0, 0, false, '群成员'],
  ['admin with edit', true, 1, 8, true, '群管理员'],
  ['admin with invite', true, 1, 4, true, '群管理员'],
  ['admin without management rights', true, 1, 0, false, '群管理员'],
  ['owner', true, 2, 0, true, '群主'],
  ['non-member', false, 0, 0, false, '尚未加入'],
] as const)(
  'renders the group card for %s without querying private group data',
  async (_, joined, role, rights, manage, label) => {
    prepare()
    const calls = vi.spyOn(api, 'call').mockResolvedValue({
      group: {
        conv_id: '20',
        conv_name: '名片群',
        member_count: 3,
        about: '介绍',
        conv_status: 0,
      },
      is_member: joined,
      role,
      admin_rights: rights,
      can_join: !joined,
      join_policy: 1,
    } as never)
    const { vm, groupEvent } = mount(ContactCardType.Group)
    await vi.waitFor(() => expect(vm.loading).toBe(false))
    expect(document.body.textContent).toContain(label)
    expect(document.body.textContent?.includes('管理群聊')).toBe(manage)
    if (joined) {
      vm.groupInfo()
      expect(groupEvent).toHaveBeenCalledWith('20')
    } else {
      expect(document.body.textContent).toContain('申请加入群聊')
      expect(document.body.textContent).not.toContain('进入群聊')
    }
    expect(calls.mock.calls.every(([name]) => name === 'api/group/card')).toBe(true)
  },
)
it('uses the authoritative private conversation when a friend starts chatting', async () => {
  prepare()
  const calls = vi
    .spyOn(api, 'call')
    .mockImplementation(async (endpoint) =>
      endpoint === 'api/user/detail'
        ? (profile as never)
        : endpoint === 'api/friend/relation'
          ? ({ is_friend: true } as never)
          : endpoint === 'api/friend/detail'
            ? (friend as never)
            : ({ conv_id: '999' } as never),
    )
  const { vm, chatEvent } = mount(ContactCardType.Person)
  await vi.waitFor(() => expect(vm.loading).toBe(false))
  await vm.startChat()
  expect(calls).toHaveBeenCalledWith('api/friend/open_conversation', { target_uid: '20' })
  expect(chatEvent).toHaveBeenCalledWith(
    expect.objectContaining({ id: '999', title: '林同学', type: 1 }),
  )
})
it('shows a pending request after submission without treating an application as membership', async () => {
  prepare()
  let applied = false
  vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/send_request') {
      applied = true
      return { status: 0 } as never
    }
    return {
      group: { conv_id: '20', conv_name: '审批群', member_count: 1, conv_status: 0 },
      is_member: false,
      can_join: !applied,
      join_policy: 1,
      request_pending: applied,
      join_hint: applied ? '申请已发送，等待管理员审核' : '',
    } as never
  })
  const { vm } = mount(ContactCardType.Group)
  await vi.waitFor(() => expect(vm.loading).toBe(false))
  vm.requestText = '你好'
  await vm.sendRequest()
  await nextTick()
  expect(document.body.textContent).toContain('等待审核')
  expect(document.body.textContent).not.toContain('进入群聊')
})
it('does not publish a late personal response after the card was closed', async () => {
  prepare()
  let finish!: (value: never) => void
  vi.spyOn(api, 'call').mockImplementation((endpoint) =>
    endpoint === 'api/friend/detail'
      ? (new Promise((resolve) => {
          finish = resolve
        }) as never)
      : (Promise.resolve({ is_friend: true }) as never),
  )
  const { stop } = mount(ContactCardType.Person, '99999')
  await vi.waitFor(() => expect(finish).toBeTypeOf('function'))
  stop()
  stops.pop()
  finish({ ...friend, profile: { ...profile, uid: '99999' } } as never)
  await nextTick()
  await nextTick()
  expect(chat.profiles['99999']).toBeUndefined()
})

it('edits a friend remark through the existing API and refreshes current display', async () => {
  prepare()
  let currentRemark = '林同学'
  const calls = vi.spyOn(api, 'call').mockImplementation(async (endpoint, req: any) => {
    if (endpoint === 'api/user/detail') return profile as never
    if (endpoint === 'api/friend/relation') return { is_friend: true } as never
    if (endpoint === 'api/friend/detail') return { ...friend, remark: currentRemark } as never
    if (endpoint === 'api/friend/update_remark') {
      currentRemark = req.remark
      return {} as never
    }
    throw new Error('unexpected ' + endpoint)
  })
  const { vm } = mount(ContactCardType.Person)
  await vi.waitFor(() => expect(vm.loading).toBe(false))
  vm.remark = '项目伙伴'
  await vm.saveRemark()
  expect(calls).toHaveBeenCalledWith('api/friend/update_remark', {
    target_uid: '20',
    remark: '项目伙伴',
  })
  expect(chat.loadSocial).toHaveBeenCalledOnce()
  expect(document.body.textContent).toContain('项目伙伴')
})
it('sends a verified stranger request from the card without creating friendship optimistically', async () => {
  prepare()
  const calls = vi
    .spyOn(api, 'call')
    .mockImplementation(async (endpoint) =>
      endpoint === 'api/user/detail'
        ? (profile as never)
        : endpoint === 'api/friend/relation'
          ? ({ is_friend: false } as never)
          : ({ status: 0 } as never),
    )
  const { vm } = mount(ContactCardType.Person)
  await vi.waitFor(() => expect(vm.loading).toBe(false))
  vm.requestText = '同一项目的同事'
  await vm.sendRequest()
  expect(calls).toHaveBeenCalledWith('api/friend/send_request', {
    target_uid: '20',
    source: 4,
    request_msg: '同一项目的同事',
  })
  expect(vm.relation.is_friend).toBe(false)
  expect(document.body.textContent).toContain('等待对方确认')
  expect(document.body.textContent).not.toContain('发消息')
})
