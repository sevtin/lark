// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref } from 'vue'
import { NMessageProvider } from 'naive-ui'
import GroupMemberSelect from '../src/components/GroupMemberSelect.vue'
import ActionDialog from '../src/components/ActionDialog.vue'
import { configureResources } from './helpers/app-config'
import { api } from '../src/api/client'
import { chat } from '../src/stores/chat'
import { contactCardOptions } from '../src/models/contact'
import { useComposer } from '../src/composables/useComposer'
import { actionDialog, closeAction, submitAction } from '../src/composables/actions'

// Exercise selection and real Naive UI controls; virtual layout is covered separately.
vi.mock('../src/components/VirtualCollection.vue', () => ({
  default: defineComponent({
    props: ['items'],
    setup(props, { slots, expose }) {
      expose({ scrollTo() {} })
      return () =>
        h(
          'div',
          props.items.map((item: unknown) => slots.default?.({ item })),
        )
    },
  }),
}))
const member = (uid: string, alias: string, role = 0) => ({
  member_uid: uid,
  alias,
  role,
  member_status: 0,
})
const owner = member('42', '我', 2)
let host: HTMLElement, unmount: () => void
beforeEach(() => {
  api.sessions.write({ uid: '42', session_id: '1' } as never)
  chat.authenticated = true
  chat.selected = { conversation: { conv_id: '90', conv_type: 2 }, settings: {} } as never
  host = document.createElement('div')
  document.body.append(host)
})
afterEach(() => {
  unmount?.()
  closeAction()
  chat.reset()
  api.sessions.clear()
  vi.restoreAllMocks()
  host.remove()
})
function mountPicker(props: Record<string, unknown> = {}) {
  const selected = ref<any[]>([]),
    id = ref('90')
  const app = createApp({
    render: () =>
      h(GroupMemberSelect, {
        ...props,
        convId: id.value,
        modelValue: selected.value,
        'onUpdate:modelValue': (value) => {
          selected.value = value
        },
      }),
  })
  app.mount(host)
  unmount = () => app.unmount()
  return { selected, id }
}
async function search(value: string) {
  const input = document.querySelector<HTMLInputElement>(
    'input[placeholder="搜索群昵称、备注、昵称或 UID"]',
  )!
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
  await nextTick()
}
async function checkRow(index = 0) {
  document.querySelectorAll<HTMLElement>('.group-member-option')[index]!.click()
  await nextTick()
}
it('loads every page, excludes self and searches aliases, local names and exact large IDs without HTTP', async () => {
  chat.friends = [{ friend_uid: '9007199254740993', remark: '同事小林', nickname: 'Lin' }] as never
  const call = vi
    .spyOn(api, 'call')
    .mockResolvedValueOnce({
      items: [owner, member('43', '研发🍀')],
      has_more: true,
      next_id: '43',
    } as never)
    .mockResolvedValueOnce({
      items: [{ ...member('9007199254740993', ''), nickname: 'Lin' }],
      has_more: false,
      next_id: '0',
    } as never)
  const { selected } = mountPicker()
  await vi.waitFor(() => expect(document.querySelectorAll('.group-member-option')).toHaveLength(2))
  expect(call).toHaveBeenNthCalledWith(2, 'api/group/member_list', {
    conv_id: '90',
    after_id: '43',
    limit: 200,
  })
  for (const query of ['同事', 'lin', '9007199254740993']) {
    await search(query)
    expect(document.querySelectorAll('.group-member-option')).toHaveLength(1)
  }
  await checkRow()
  expect(selected.value).toEqual([{ uid: '9007199254740993', name: 'Lin' }])
  await search('研发')
  expect(selected.value).toHaveLength(1)
  await search('missing')
  expect(document.body.textContent).toContain('没有匹配的群成员')
  expect(call).toHaveBeenCalledTimes(2)
})
it('keeps successful pages and retries the failed cursor', async () => {
  const call = vi
    .spyOn(api, 'call')
    .mockResolvedValueOnce({ items: [owner], has_more: true, next_id: '42' } as never)
    .mockRejectedValueOnce(new Error('暂时断开'))
    .mockResolvedValueOnce({
      items: [member('43', '恢复成员')],
      has_more: false,
      next_id: '0',
    } as never)
  mountPicker()
  await vi.waitFor(() => expect(document.body.textContent).toContain('暂时断开'))
  ;[...document.querySelectorAll('button')]
    .find((button) => button.textContent?.includes('重试加载成员'))!
    .click()
  await vi.waitFor(() => expect(document.querySelectorAll('.group-member-option')).toHaveLength(1))
  expect(call).toHaveBeenNthCalledWith(3, 'api/group/member_list', {
    conv_id: '90',
    after_id: '42',
    limit: 200,
  })
})
it('ignores a previous group response and does not continue its pages', async () => {
  let finish!: (value: any) => void
  const call = vi
    .spyOn(api, 'call')
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = resolve
        }),
    )
    .mockResolvedValue({
      items: [member('99', '新群成员')],
      has_more: false,
      next_id: '0',
    } as never)
  const { id } = mountPicker()
  id.value = '91'
  await nextTick()
  await vi.waitFor(() => expect(document.body.textContent).toContain('新群成员'))
  finish({ items: [member('88', '旧群成员')], has_more: true, next_id: '88' })
  await nextTick()
  await nextTick()
  expect(document.body.textContent).not.toContain('旧群成员')
  expect(call).toHaveBeenCalledTimes(2)
})
it('limits selection without preventing deselection or losing hidden selections', async () => {
  vi.spyOn(api, 'call').mockResolvedValue({
    items: [owner, member('43', 'A'), member('44', 'B')],
    has_more: false,
  } as never)
  const { selected } = mountPicker({ max: 1 })
  await vi.waitFor(() => expect(document.querySelectorAll('.group-member-option')).toHaveLength(2))
  await checkRow()
  await checkRow(1)
  expect(selected.value).toEqual([{ uid: '43', name: 'A' }])
  await checkRow()
  expect(selected.value).toEqual([])
})
async function mountComposer() {
  let composer!: ReturnType<typeof useComposer>
  const Host = defineComponent({
    setup() {
      composer = useComposer(ref(null))
      return () => h(ActionDialog)
    },
  })
  const app = createApp({ render: () => h(NMessageProvider, null, { default: () => h(Host) }) })
  app.mount(host)
  unmount = () => app.unmount()
  return composer
}
it('switches between friend and group card pickers outside the search field', async () => {
  chat.friends = [{ friend_uid: '9007199254740993', remark: '同事小林', nickname: 'Lin' }] as never
  chat.groups = [{ conv_id: '9007199254740995', conv_type: 2, conv_name: '项目群' }] as never
  const composer = await mountComposer()
  composer.share('card')
  await nextTick()
  expect(document.querySelector('input[placeholder="输入用户或群 ID"]')).toBeNull()
  const picker = document.querySelector<HTMLElement>('.n-base-selection')!
  expect(picker).toBeTruthy()
  expect(picker.textContent).toContain('搜索并选择好友')
  expect(document.querySelectorAll('input:not([type="radio"])')).toHaveLength(1)
  const categories = [...document.querySelectorAll<HTMLElement>('.n-radio-button')]
  expect(categories.map((button) => button.textContent)).toEqual(['好友', '群聊'])
  actionDialog.values.target = 'friend:9007199254740993'
  categories[1]!.click()
  await nextTick()
  expect(actionDialog.values.target).toBeNull()
  expect(picker.textContent).toContain('搜索并选择群聊')
  expect(contactCardOptions('friend', chat.friends, chat.groups, chat.profiles)).toEqual([
    { label: '同事小林', value: 'friend:9007199254740993' },
  ])
  expect(contactCardOptions('group', chat.friends, chat.groups, chat.profiles)).toEqual([
    { label: '项目群', value: 'group:9007199254740995' },
  ])
})
it('submits selected group members as private visibility IDs, without ID input fields', async () => {
  vi.spyOn(api, 'call').mockResolvedValue({
    items: [owner, member('9007199254740993', '研发🍀')],
    has_more: false,
  } as never)
  const send = vi.spyOn(chat, 'send').mockResolvedValue(true)
  const composer = await mountComposer()
  composer.share('private_message')
  expect(actionDialog.action?.fields.map((field) => field.type)).toEqual([
    'group_members',
    'textarea',
  ])
  await vi.waitFor(() => expect(document.querySelectorAll('.group-member-option')).toHaveLength(1))
  expect(await submitAction()).toBe(false)
  await checkRow()
  actionDialog.values.content = '仅你可见'
  expect(await submitAction()).toBe(true)
  expect(send).toHaveBeenCalledWith(
    '仅你可见',
    1,
    JSON.stringify({ content: '仅你可见' }),
    undefined,
    ['9007199254740993'],
  )
})
it('sends inline selected mentions with UTF-16 offsets', async () => {
  const send = vi.spyOn(chat, 'send').mockResolvedValue(true)
  const composer = await mountComposer()
  composer.draft.value = '@研'
  composer.mentionTrigger.value = { start: 0, end: 2, query: '研' }
  await composer.selectMention({ uid: '43', name: '研发🍀' })
  expect(composer.draft.value).toBe('')
  expect(composer.activeDraftMentions.value).toEqual([{ uid: '43', display_name: '研发🍀' }])
  composer.draft.value += '@小'
  composer.mentionTrigger.value = { start: 0, end: 2, query: '小' }
  await composer.selectMention({ uid: '44', name: '小林' })
  expect(composer.draft.value).toBe('')
  composer.draft.value += '开会'
  await composer.send()
  const text = '@研发🍀 @小林 开会'
  expect(send).toHaveBeenCalledWith(
    text,
    6,
    JSON.stringify({
      content: text,
      mentions: [
        { uid: '43', display_name: '研发🍀', offset: 0, length: 5 },
        { uid: '44', display_name: '小林', offset: 6, length: 3 },
      ],
    }),
    undefined,
  )
})
it('sends inline @all as the all-members intent rather than expanding member IDs', async () => {
  const send = vi.spyOn(chat, 'send').mockResolvedValue(true)
  const composer = await mountComposer()
  composer.draft.value = '@'
  composer.mentionTrigger.value = { start: 0, end: 1, query: '' }
  await composer.selectMention({ uid: '0', name: '所有人' })
  expect(composer.draft.value).toBe('')
  composer.draft.value += '通知'
  await composer.send()
  expect(send).toHaveBeenCalledWith(
    '@所有人 通知',
    6,
    JSON.stringify({
      content: '@所有人 通知',
      mentions: [{ uid: '0', display_name: '所有人', offset: 0, length: 4 }],
    }),
    undefined,
  )
})

it('uses API aliases, nicknames and avatars without depending on local profiles', async () => {
  await configureResources()
  chat.friends = [{ friend_uid: '44', remark: '本地备注', nickname: '旧昵称' }] as never
  vi.spyOn(api, 'call').mockResolvedValue({
    items: [
      owner,
      {
        ...member('43', '群内别名'),
        nickname: '公开昵称',
        avatar_small: '43.png',
      },
      { ...member('44', ''), nickname: '接口昵称', avatar_small: '44.png' },
    ],
    has_more: false,
    next_id: '44',
  } as never)
  const { selected } = mountPicker()
  await vi.waitFor(() => expect(document.querySelectorAll('.group-member-option')).toHaveLength(2))
  expect(document.body.textContent).toContain('群内别名')
  expect(document.body.textContent).toContain('接口昵称')
  expect([...host.querySelectorAll('img')].map((image) => image.getAttribute('src'))).toEqual([
    'https://example.test/43.png',
    'https://example.test/44.png',
  ])
  await checkRow(1)
  expect(selected.value).toEqual([{ uid: '44', name: '接口昵称' }])
})
