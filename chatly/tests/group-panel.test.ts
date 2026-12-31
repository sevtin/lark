// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { NMessageProvider } from 'naive-ui'
import GroupPanel from '../src/components/GroupPanel.vue'
import ActionDialog from '../src/components/ActionDialog.vue'
import { actionDialog, submitAction } from '../src/composables/actions'
import { api } from '../src/api/client'
import { chat } from '../src/stores/chat'
import type { Conversation } from '../src/models/chat'
vi.mock('../src/models/chat-cache', () => ({
  writeChatCachePage: vi.fn().mockResolvedValue(undefined),
  ChatCacheSupersededError: class extends Error {},
}))
// Group permissions are tested independently of virtual viewport measurements.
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
let unmount: (() => void) | undefined
afterEach(() => {
  unmount?.()
  actionDialog.show = false
  chat.reset()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})
it('shows applicant profiles and disables approval for expired requests in group details', async () => {
  vi.spyOn(chat, 'refreshGroup').mockResolvedValue({ conv_id: '90', conv_name: '审批群' } as never)
  vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/self_detail')
      return { role: 1, member_status: 0, admin_rights: 4 } as never
    if (endpoint === 'api/group/request_list')
      return {
        items: [
          {
            request_id: '1',
            applicant_uid: '43',
            nickname: '有效申请人',
            avatar_small: 'a.png',
            status: 0,
            expires_ts: 0,
          },
          {
            request_id: '2',
            applicant_uid: '44',
            nickname: '过期申请人',
            status: 0,
            expires_ts: Date.now() - 1,
          },
        ],
        has_more: false,
      } as never
    return {} as never
  })
  const host = mountGroupPanel()
  await vi.waitFor(() => expect(host.textContent).toContain('入群申请'))
  ;[...host.querySelectorAll<HTMLElement>('.n-tabs-tab')]
    .find((el) => el.textContent === '入群申请')!
    .click()
  await vi.waitFor(() => expect(host.textContent).toContain('过期申请人'))
  const rows = [...host.querySelectorAll('.setting-row')]
  const pending = rows.find((row) => row.textContent?.includes('有效申请人'))!
  const expired = rows.find((row) => row.textContent?.includes('过期申请人'))!
  expect(pending.querySelectorAll('button')).toHaveLength(2)
  expect(expired.querySelectorAll('button')).toHaveLength(0)
  expect(expired.textContent).toContain('已过期')
  const { configureResources } = await import('./helpers/app-config')
  await configureResources('http://127.0.0.1:8083/files')
  await nextTick()
  expect(pending.querySelector('img')?.getAttribute('src')).toContain('a.png')
})

it.each(['requests', 'config'])(
  'returns to group information when the current %s tab loses permission',
  async (tab) => {
    let role = 2
    vi.spyOn(chat, 'refreshGroup').mockResolvedValue({
      conv_id: '90',
      conv_name: '角色变更',
    } as never)
    vi.spyOn(api, 'call').mockImplementation(
      async (endpoint) =>
        (endpoint === 'api/group/self_detail' ? { role, member_status: 0 } : {}) as never,
    )
    const host = mountGroupPanel()
    await vi.waitFor(() => expect(host.textContent).toContain('群设置'))
    const vm = groupState(host)
    vm.tab = tab
    await nextTick()
    role = 0
    await vm.load()
    await nextTick()
    expect(vm.tab).toBe('about')
    expect(host.textContent).toContain('我的群昵称')
    expect(host.textContent).not.toContain('群设置')
    expect(host.textContent).not.toContain('入群申请')
  },
)

it('lets the owner adjust an existing administrator without revoking the role first', async () => {
  vi.spyOn(chat, 'refreshGroup').mockResolvedValue({
    conv_id: '90',
    conv_name: '管理员权限',
  } as never)
  const member = { member_uid: '43', role: 1, member_status: 0, admin_rights: 4 }
  const calls = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/self_detail') return { role: 2, member_status: 0 } as never
    if (endpoint === 'api/group/member_list') return { items: [member], has_more: false } as never
    return {} as never
  })
  const host = mountGroupPanel()
  await vi.waitFor(() => expect(host.textContent).toContain('管理员权限'))
  groupState(host).tab = 'members'
  await vi.waitFor(() => expect(host.textContent).toContain('修改管理员权限'))
  ;[...host.querySelectorAll<HTMLButtonElement>('button')]
    .find((button) => button.textContent?.trim() === '修改管理员权限')!
    .click()
  expect(actionDialog.values.admin_rights).toBe(4)
  actionDialog.values.admin_rights = 8
  expect(await submitAction()).toBe(true)
  expect(calls).toHaveBeenCalledWith('api/group/add_admin', {
    conv_id: '90',
    target_uid: '43',
    admin_rights: 8,
  })
})
it('rejects empty or overflowing mute durations and reserves permanent mute for explicit zero', async () => {
  vi.spyOn(chat, 'refreshGroup').mockResolvedValue({ conv_id: '90', conv_name: 'Mute QA' } as never)
  const calls = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/self_detail')
      return { role: 2, member_status: 0, member_uid: '42' } as never
    return {} as never
  })
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () => h(NMessageProvider, null, { default: () => h(GroupPanel, { id: '90' }) }),
  })
  app.mount(host)
  unmount = () => app.unmount()
  await vi.waitFor(() => expect(host.textContent).toContain('Mute QA'))
  const vm = [...host.querySelectorAll('*')]
    .map((el) => (el as any).__vueParentComponent)
    .find((component) => component?.type.__name === 'GroupPanel')!.setupState
  const member = { member_uid: '43', role: 0, member_status: 0 }
  for (const minutes of [null, -1, 0.5, Number.MAX_SAFE_INTEGER]) {
    vm.memberAction('mute_member', member)
    actionDialog.values.minutes = minutes
    expect(await submitAction()).toBe(false)
    expect(actionDialog.error).not.toBe('')
  }
  expect(
    calls.mock.calls.filter(([endpoint]) => endpoint === 'api/group/mute_member'),
  ).toHaveLength(0)
  vm.memberAction('mute_member', member)
  actionDialog.values.minutes = 0
  expect(await submitAction()).toBe(true)
  expect(calls).toHaveBeenCalledWith('api/group/mute_member', {
    conv_id: '90',
    target_uid: '43',
    until_ts: 0,
  })
})
it('updates the chat header and group list after inviting a member through the group panel', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
  let count = 2
  const details = () => ({
    conv_id: '90',
    conv_type: 2,
    conv_name: 'QA group',
    member_count: count,
  })
  chat.groups = [details() as never]
  chat.selected = {
    conversation: details(),
    settings: { conv_id: '90' },
    unread_count: 0,
  } as Conversation
  chat.conversations = [chat.selected]
  chat.decorate()
  vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/detail') return details() as never
    if (endpoint === 'api/group/self_detail')
      return { role: 2, member_status: 0, member_uid: '42' } as never
    if (endpoint === 'api/group/member_task_status')
      return {
        pending_count: 500,
        succeeded_count: 9500,
        failed_count: 500,
        failed_member_uids: ['43'],
      } as never
    if (endpoint === 'api/group/add_member') {
      count = 3
      return {} as never
    }
    if (endpoint === 'api/conversation/details')
      return {
        items: [{ conversation: details(), settings: { conv_id: '90' }, unread_count: 0 }],
      } as never
    if (endpoint === 'api/group/member_list')
      return { items: [], has_more: false, next_id: '0' } as never
    return {} as never
  })
  const container = document.createElement('div')
  document.body.append(container)
  const app = createApp({
    render: () =>
      h(NMessageProvider, null, {
        default: () => [
          h(
            'span',
            { class: 'chat-member-count' },
            String(chat.selected?.conversation.member_count),
          ),
          h(GroupPanel, { id: '90' }),
          h(ActionDialog),
        ],
      }),
  })
  app.mount(container)
  unmount = () => app.unmount()
  await vi.waitFor(() => expect(container.textContent).toContain('QA group'))
  ;[...container.querySelectorAll<HTMLElement>('.n-tabs-tab')]
    .find((el) => el.textContent?.includes('群成员'))!
    .click()
  await vi.waitFor(() =>
    expect(
      [...container.querySelectorAll('button')].some((el) => el.textContent?.includes('邀请好友')),
    ).toBe(true),
  )
  ;[...container.querySelectorAll<HTMLButtonElement>('button')]
    .find((el) => el.textContent?.includes('邀请好友'))!
    .click()
  await nextTick()
  actionDialog.values.member_uids = ['43']
  ;[...document.querySelectorAll<HTMLButtonElement>('.n-modal button')]
    .find((el) => el.textContent?.includes('保存'))!
    .click()
  await vi.waitFor(() => {
    expect(count).toBe(3)
    expect(container.querySelector('.chat-member-count')?.textContent).toBe('3')
    expect(chat.groups[0]?.member_count).toBe(3)
  })
  ;[...container.querySelectorAll<HTMLButtonElement>('button')]
    .find((button) => button.textContent?.includes('查看成员任务进度'))!
    .click()
  await vi.waitFor(() => expect(actionDialog.action?.title).toBe('成员任务进度'))
  expect(actionDialog.action?.description).toContain('已处理 9500 人，待处理 500 人，未加入 500 人')
  expect(actionDialog.action?.description).toContain('43')
})

it('reads new group details after an invite even while the initial refresh is still in flight', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
  let count = 2
  const details = () => ({
    conv_id: '90',
    conv_type: 2,
    conv_name: 'Race group',
    member_count: count,
  })
  chat.groups = [details() as never]
  let releaseInitial!: () => void
  const refresh = vi
    .spyOn(chat, 'refreshConversations')
    .mockImplementationOnce(
      () =>
        new Promise<void>((resolve) => {
          releaseInitial = resolve
        }),
    )
    .mockResolvedValue(undefined)
  const calls = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/detail') return details() as never
    if (endpoint === 'api/group/self_detail')
      return { role: 2, member_status: 0, member_uid: '42' } as never
    if (endpoint === 'api/group/add_member') {
      count = 3
      return { task_id: '1', queued_member_count: 1 } as never
    }
    return {} as never
  })
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () => h(NMessageProvider, null, { default: () => h(GroupPanel, { id: '90' }) }),
  })
  app.mount(host)
  unmount = () => app.unmount()
  await vi.waitFor(() => expect(refresh).toHaveBeenCalledOnce())
  const vm = [...host.querySelectorAll('*')]
    .map((el) => (el as any).__vueParentComponent)
    .find((component) => component?.type.__name === 'GroupPanel')!.setupState
  vm.invite()
  actionDialog.values.member_uids = ['43']
  const submission = submitAction()
  await vi.waitFor(() => expect(count).toBe(3))
  releaseInitial()
  await submission
  expect(chat.groups[0]?.member_count).toBe(3)
  expect(calls.mock.calls.filter(([endpoint]) => endpoint === 'api/group/detail')).toHaveLength(2)
})

it.each([
  { rights: 4, edit: false, moderate: false, invite: true },
  { rights: 8, edit: true, moderate: false, invite: false },
  { rights: 16, edit: false, moderate: false, invite: false },
  { rights: 32, edit: false, moderate: true, invite: false },
  { rights: 63, edit: true, moderate: true, invite: true },
])(
  'shows only granted actions for administrator rights $rights',
  async ({ rights, edit, moderate, invite }) => {
    vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
    vi.spyOn(chat, 'refreshGroup').mockResolvedValue({
      conv_id: '90',
      conv_name: 'Limited admin',
    } as never)
    vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
      if (endpoint === 'api/group/self_detail')
        return { role: 1, member_status: 0, member_uid: '42', admin_rights: rights } as never
      if (endpoint === 'api/group/member_list')
        return {
          items: [{ member_uid: '43', role: 0, member_status: 0 }],
          has_more: false,
        } as never
      return {} as never
    })
    const host = document.createElement('div')
    document.body.append(host)
    const app = createApp({
      render: () => h(NMessageProvider, null, { default: () => h(GroupPanel, { id: '90' }) }),
    })
    app.mount(host)
    unmount = () => app.unmount()
    await vi.waitFor(() => expect(host.textContent).toContain('Limited admin'))
    expect(host.textContent).not.toContain('查看成员任务进度')
    expect(host.textContent?.includes('编辑群资料')).toBe(edit)
    expect(host.textContent?.includes('全员禁言')).toBe(moderate)
    expect(host.textContent?.includes('入群申请')).toBe(invite)
    ;[...host.querySelectorAll<HTMLElement>('.n-tabs-tab')]
      .find((el) => el.textContent?.includes('群成员'))!
      .click()
    await vi.waitFor(() => expect(host.textContent).toContain('43'))
    expect(host.textContent?.includes('邀请好友')).toBe(invite)
    expect(!!host.querySelector('.member-actions')).toBe(moderate)
  },
)

it.each(['resolve', 'reject'])(
  'ignores an older group load that %ss after switching groups',
  async (outcome) => {
    let finishOld!: (value: never) => void
    vi.spyOn(chat, 'refreshGroup').mockImplementation((id) =>
      id === '90'
        ? new Promise((resolve, reject) => {
            finishOld =
              outcome === 'resolve' ? resolve : () => reject(new Error('Old group failed'))
          })
        : Promise.resolve({ conv_id: '91', conv_name: 'Current group' } as never),
    )
    vi.spyOn(api, 'call').mockImplementation(async (endpoint, data) => {
      if (endpoint === 'api/group/self_detail')
        return {
          role: (data as { conv_id: string }).conv_id === '90' ? 2 : 0,
          member_status: 0,
        } as never
      return {} as never
    })
    const { ref } = await import('vue')
    const id = ref('90')
    const host = document.createElement('div')
    document.body.append(host)
    const app = createApp({
      render: () => h(NMessageProvider, null, { default: () => h(GroupPanel, { id: id.value }) }),
    })
    app.mount(host)
    unmount = () => app.unmount()
    id.value = '91'
    await vi.waitFor(() => expect(host.textContent).toContain('Current group'))
    finishOld({ conv_id: '90', conv_name: 'Old group' } as never)
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(host.textContent).toContain('Current group')
    expect(host.textContent).not.toContain('Old group')
    expect(host.textContent).not.toContain('Old group failed')
    expect(host.textContent).not.toContain('编辑群资料')
  },
)

it.each([
  { policy: 0, permissions: 0, banned: 0, until: 0, allowed: false },
  { policy: 1, permissions: 0, banned: 0, until: 0, allowed: true },
  { policy: 1, permissions: 4, banned: 0, until: 0, allowed: false },
  { policy: 1, permissions: 0, banned: 4, until: 0, allowed: false },
  { policy: 1, permissions: 0, banned: 4, until: 1, allowed: true },
  { policy: 1, permissions: 0, banned: 4, until: Date.now() + 600000, allowed: false },
])(
  'applies member invitation policy and restrictions $policy/$permissions/$banned/$until',
  async ({ policy, permissions, banned, until, allowed }) => {
    vi.spyOn(chat, 'refreshGroup').mockResolvedValue({
      conv_id: '90',
      conv_name: 'Member group',
      permissions,
    } as never)
    vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
      if (endpoint === 'api/group/self_detail')
        return { role: 0, member_status: 0, banned_rights: banned, banned_until_ts: until } as never
      if (endpoint === 'api/group/config') return { invite_policy: policy } as never
      if (endpoint === 'api/group/member_list') return { items: [], has_more: false } as never
      return {} as never
    })
    const host = document.createElement('div')
    document.body.append(host)
    const app = createApp({
      render: () => h(NMessageProvider, null, { default: () => h(GroupPanel, { id: '90' }) }),
    })
    app.mount(host)
    unmount = () => app.unmount()
    await vi.waitFor(() => expect(host.textContent).toContain('Member group'))
    ;[...host.querySelectorAll<HTMLElement>('.n-tabs-tab')]
      .find((el) => el.textContent?.includes('群成员'))!
      .click()
    await nextTick()
    expect(host.textContent?.includes('邀请好友')).toBe(allowed)
    expect(host.textContent).not.toContain('入群申请')
    expect(host.textContent).not.toContain('编辑群资料')
  },
)

function groupState(host: HTMLElement) {
  return (
    host.querySelector('.group-panel') as HTMLElement & {
      __vueParentComponent: {
        setupState: {
          tab: string
          load(): Promise<void>
          memberDetail(uid: string): Promise<void>
          creationProgress(): Promise<void>
          edit(): void
          invite(): void
        }
      }
    }
  ).__vueParentComponent.setupState
}
function mountGroupPanel() {
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () => h(NMessageProvider, null, { default: () => h(GroupPanel, { id: '90' }) }),
  })
  app.mount(host)
  unmount = () => app.unmount()
  return host
}

it('shows cached group information and member controls while detail refresh is delayed', async () => {
  chat.groups = [{ conv_id: '90', conv_name: '已缓存群聊', member_count: 2 }] as never
  let finish!: (value: never) => void
  vi.spyOn(chat, 'refreshGroup').mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = resolve
      }),
  )
  vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/self_detail')
      return { member_uid: '42', role: 0, member_status: 0 } as never
    if (endpoint === 'api/group/config') return { invite_policy: 0 } as never
    return {} as never
  })
  const host = mountGroupPanel()
  await vi.waitFor(() => expect(host.textContent).toContain('已缓存群聊'))
  await vi.waitFor(() => expect(host.textContent).toContain('我的群昵称'))
  expect(host.textContent).toContain('2 位成员')
  finish({ conv_id: '90', conv_name: '最新群聊', member_count: 3 } as never)
  await vi.waitFor(() => expect(host.textContent).toContain('最新群聊'))
})

it('refreshes member roles and controls when the server member version changes', async () => {
  let version = '1',
    targetRole = 0
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
  vi.spyOn(chat, 'refreshGroup').mockImplementation(
    async () => ({ conv_id: '90', conv_name: 'Role refresh', member_ver: version }) as never,
  )
  vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/self_detail')
      return { member_uid: '42', role: 1, member_status: 0, admin_rights: 32 } as never
    if (endpoint === 'api/group/member_list')
      return {
        items: [{ member_uid: '43', role: targetRole, member_status: 0 }],
        has_more: false,
      } as never
    return {} as never
  })
  const host = mountGroupPanel()
  await vi.waitFor(() => expect(host.textContent).toContain('Role refresh'))
  ;[...host.querySelectorAll<HTMLElement>('.n-tabs-tab')]
    .find((x) => x.textContent?.includes('群成员'))!
    .click()
  await vi.waitFor(() => expect(host.querySelector('.member-actions')).not.toBeNull())
  version = '2'
  targetRole = 1
  await groupState(host).load()
  await vi.waitFor(() => {
    expect(host.querySelector('.member-card')?.textContent).toContain('管理员')
    expect(host.querySelector('.member-actions')).toBeNull()
  })
})

it('removes stale member data and controls when membership is revoked', async () => {
  let revoked = false
  vi.spyOn(chat, 'refreshGroup').mockResolvedValue({
    conv_id: '90',
    conv_name: 'Revoked group',
  } as never)
  vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/self_detail') {
      if (revoked) throw new Error('不是有效会话成员')
      return { role: 2, member_status: 0 } as never
    }
    return {} as never
  })
  const host = mountGroupPanel()
  await vi.waitFor(() => expect(host.textContent).toContain('编辑群资料'))
  revoked = true
  await groupState(host).load()
  expect(host.textContent).toContain('不是有效会话成员')
  expect(host.textContent).not.toContain('编辑群资料')
  expect(host.textContent).not.toContain('群成员')
  expect(host.textContent).not.toContain('修改')
  expect(host.textContent).not.toContain('退出群聊')
})

it.each([
  { role: 0, rights: 3, until: 1, muted: false },
  { role: 0, rights: 3, until: 0, muted: true },
  { role: 1, rights: 3, until: Date.now() + 600000, muted: true },
  { role: 2, rights: 3, until: 0, muted: false },
  { role: 0, rights: 4, until: 0, muted: false },
])(
  'matches server mute semantics in member details $role/$rights/$until',
  async ({ role, rights, until, muted }) => {
    vi.spyOn(chat, 'refreshGroup').mockResolvedValue({
      conv_id: '90',
      conv_name: 'Mute expiry',
    } as never)
    vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
      if (endpoint === 'api/group/self_detail') return { role: 0, member_status: 0 } as never
      if (endpoint === 'api/group/member_detail')
        return { member_uid: '43', role, banned_rights: rights, banned_until_ts: until } as never
      return {} as never
    })
    const host = mountGroupPanel()
    await vi.waitFor(() => expect(host.textContent).toContain('Mute expiry'))
    await groupState(host).memberDetail('43')
    await vi.waitFor(() =>
      expect(document.body.textContent).toContain(
        `成员 43 · ${['普通成员', '管理员', '群主'][role]} · ${muted ? '已禁言' : '正常'}`,
      ),
    )
  },
)

it('does not close a new group when an old leave request finishes', async () => {
  const { ref } = await import('vue')
  const { submitAction } = await import('../src/composables/actions')
  const id = ref('90')
  vi.spyOn(chat, 'refreshGroup').mockImplementation(
    async (id) => ({ conv_id: id, conv_name: `Group ${id}` }) as never,
  )
  let finish!: (value: never) => void
  vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/self_detail') return { role: 0, member_status: 0 } as never
    if (endpoint === 'api/group/leave') return new Promise((resolve) => (finish = resolve)) as never
    return {} as never
  })
  const social = vi.spyOn(chat, 'loadSocial').mockResolvedValue(undefined)
  const refresh = vi.spyOn(chat, 'refreshConversations').mockResolvedValue(undefined)
  const left = vi.fn()
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () =>
      h(NMessageProvider, null, {
        default: () => h(GroupPanel, { id: id.value, onLeft: left }),
      }),
  })
  app.mount(host)
  unmount = () => app.unmount()
  await vi.waitFor(() => expect(host.textContent).toContain('Group 90'))
  ;[...host.querySelectorAll<HTMLButtonElement>('button')]
    .find((button) => button.textContent?.includes('退出群聊'))!
    .click()
  const submitting = submitAction()
  id.value = '91'
  chat.selected = { conversation: { conv_id: '91' }, settings: {}, unread_count: 0 } as Conversation
  await vi.waitFor(() => expect(host.textContent).toContain('Group 91'))
  finish({} as never)
  await submitting
  expect(chat.selected?.conversation.conv_id).toBe('91')
  expect(left).not.toHaveBeenCalled()
  expect(social).not.toHaveBeenCalled()
  expect(refresh).not.toHaveBeenCalled()
})

it('coalesces progress reads and never replaces a newer edit form', async () => {
  vi.spyOn(chat, 'refreshGroup').mockResolvedValue({
    conv_id: '90',
    conv_name: 'Progress race',
  } as never)
  let finish!: (value: never) => void
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/self_detail') return { role: 2, member_status: 0 } as never
    if (endpoint === 'api/group/member_task_status')
      return new Promise((resolve) => {
        finish = resolve
      }) as never
    return {} as never
  })
  const host = mountGroupPanel()
  await vi.waitFor(() => expect(host.textContent).toContain('Progress race'))
  const vm = groupState(host)
  const reading = vm.creationProgress()
  void vm.creationProgress()
  const reads = request.mock.calls.filter(
    ([endpoint]) => endpoint === 'api/group/member_task_status',
  )
  expect(reads).toHaveLength(1)
  vm.edit()
  actionDialog.values.about = 'keep my draft'
  finish({ pending_count: 0, succeeded_count: 1, failed_count: 0, failed_member_uids: [] } as never)
  await reading
  expect(actionDialog.action?.title).toBe('编辑群资料')
  expect(actionDialog.values.about).toBe('keep my draft')
})

it('retains an accepted invitation task after a group refresh fails', async () => {
  const { submitAction } = await import('../src/composables/actions')
  const refresh = vi
    .spyOn(chat, 'refreshGroup')
    .mockResolvedValue({ conv_id: '90', conv_name: 'Accepted task' } as never)
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/self_detail') return { role: 0, member_status: 0 } as never
    if (endpoint === 'api/group/config') return { invite_policy: 1 } as never
    if (endpoint === 'api/group/add_member')
      return { task_id: '55', queued_member_count: 1 } as never
    if (endpoint === 'api/group/member_task_status')
      return { pending_count: 1, succeeded_count: 0, failed_count: 0 } as never
    return {} as never
  })
  const host = mountGroupPanel()
  await vi.waitFor(() => expect(host.textContent).toContain('Accepted task'))
  const vm = groupState(host)
  vm.invite()
  actionDialog.values.member_uids = ['43']
  refresh.mockRejectedValueOnce(new Error('temporary offline'))
  expect(await submitAction()).toBe(true)
  expect(host.textContent).toContain('temporary offline')
  await vm.load()
  await nextTick()
  expect(host.textContent).toContain('查看成员任务进度')
  await vm.creationProgress()
  expect(request).toHaveBeenCalledWith('api/group/member_task_status', {
    conv_id: '90',
    task_id: '55',
  })
})

it('uploads a selected group avatar through OSS and reuses it if saving is retried', async () => {
  const { submitAction } = await import('../src/composables/actions')
  vi.spyOn(chat, 'refreshGroup').mockResolvedValue({
    conv_id: '90',
    conv_name: 'Avatar group',
    avatar: 'https://example.test/old.png',
  } as never)
  vi.spyOn(chat, 'loadSocial').mockResolvedValue(undefined)
  let saves = 0
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/self_detail') return { role: 2, member_status: 0 } as never
    if (endpoint === 'api/oss/upload_avatar') return { resource_id: 'new.png' } as never
    if (endpoint === 'api/group/update' && ++saves === 1) throw new Error('保存失败，请重试')
    return {} as never
  })
  const host = mountGroupPanel()
  await vi.waitFor(() => expect(host.textContent).toContain('Avatar group'))
  groupState(host).edit()
  expect(actionDialog.action?.fields.find((field) => field.key === 'avatar')?.type).toBe('avatar')
  const file = new File(['image'], 'group.png', { type: 'image/png' })
  actionDialog.values.avatar = file
  expect(await submitAction()).toBe(false)
  expect(
    request.mock.calls.find(([endpoint]) => endpoint === 'api/oss/upload_avatar')?.[1],
  ).toBeInstanceOf(FormData)
  expect(await submitAction()).toBe(true)
  expect(
    request.mock.calls.filter(([endpoint]) => endpoint === 'api/oss/upload_avatar'),
  ).toHaveLength(1)
  expect(request).toHaveBeenCalledWith(
    'api/group/update',
    expect.objectContaining({ conv_id: '90', avatar: 'new.png' }),
  )
})

it('does not save an avatar after switching groups while the upload is pending', async () => {
  const { ref } = await import('vue')
  const { submitAction } = await import('../src/composables/actions')
  const id = ref('90')
  vi.spyOn(chat, 'refreshGroup').mockImplementation(
    async (value) => ({ conv_id: value, conv_name: `Group ${value}` }) as never,
  )
  let finish!: (value: never) => void
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/group/self_detail') return { role: 2, member_status: 0 } as never
    if (endpoint === 'api/oss/upload_avatar')
      return new Promise((resolve) => {
        finish = resolve
      }) as never
    return {} as never
  })
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () => h(NMessageProvider, null, { default: () => h(GroupPanel, { id: id.value }) }),
  })
  app.mount(host)
  unmount = () => app.unmount()
  await vi.waitFor(() => expect(host.textContent).toContain('Group 90'))
  groupState(host).edit()
  actionDialog.values.avatar = new File(['image'], 'group.png', { type: 'image/png' })
  const saving = submitAction()
  id.value = '91'
  await vi.waitFor(() => expect(host.textContent).toContain('Group 91'))
  finish({ resource_id: 'old-upload.png' } as never)
  await saving
  expect(request.mock.calls.some(([endpoint]) => endpoint === 'api/group/update')).toBe(false)
})
