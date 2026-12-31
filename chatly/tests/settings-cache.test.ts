// @vitest-environment happy-dom
import './helpers/virtual-layout'
import { configureResources } from './helpers/app-config'
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { NMessageProvider } from 'naive-ui'
import SettingsPanel from '../src/components/SettingsPanel.vue'
import ContactCardDialog from '../src/components/ContactCardDialog.vue'
import type { ContactCardSnapshot, ContactCardType } from '../src/models/contact'
import ActionDialog from '../src/components/ActionDialog.vue'
import { actionDialog, submitAction } from '../src/composables/actions'
import { chat } from '../src/stores/chat'
import { api } from '../src/api/client'
const cleanups: (() => void)[] = []
afterEach(() => {
  cleanups.splice(0).forEach((cleanup) => cleanup())
  chat.reset()
  vi.restoreAllMocks()
})
async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 20))
  await nextTick()
}
it('exposes list cache clearing in settings and reloads friends, groups, then conversations once', async () => {
  vi.spyOn(api, 'call').mockResolvedValue({ devices: [] } as never)
  const calls: string[] = []
  let finish!: () => void
  const task = new Promise<void>((resolve) => {
    finish = resolve
  })
  const clear = vi.spyOn(chat, 'clearListCache').mockImplementation(async () => {
    calls.push('clear')
    await task
  })
  vi.spyOn(chat, 'loadSocial').mockImplementation(async () => {
    calls.push('social')
  })
  vi.spyOn(chat, 'loadConversations').mockImplementation(async () => {
    calls.push('conversations')
  })
  const container = document.createElement('div')
  document.body.append(container)
  const app = createApp({
    render: () => h(NMessageProvider, null, { default: () => h(SettingsPanel) }),
  })
  app.mount(container)
  expect(container.textContent).not.toContain('系统提示语言')
  cleanups.push(() => {
    app.unmount()
    container.remove()
  })
  await flush()
  ;[...container.querySelectorAll<HTMLElement>('.n-tabs-tab')]
    .find((el) => el.textContent?.includes('本地缓存'))!
    .click()
  await flush()
  const button = [...container.querySelectorAll<HTMLButtonElement>('button')].find((el) =>
    el.textContent?.includes('清除并重新同步'),
  )!
  expect(button).toBeTruthy()
  button.click()
  button.click()
  await flush()
  expect(clear).toHaveBeenCalledTimes(1)
  expect(calls).toEqual(['clear'])
  finish()
  await flush()
  expect(calls).toEqual(['clear', 'social', 'conversations'])
  expect(button.disabled).toBe(false)
})

it('stores only the uploaded resource ID for all profile avatar sizes', async () => {
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/oss/upload_avatar')
      return { resource_id: 'photo.png', url: 'https://cdn.test/files/photo.png' } as never
    return { devices: [] } as never
  })
  const host = document.createElement('div')
  const app = createApp({
    render: () => h(NMessageProvider, null, { default: () => h(SettingsPanel) }),
  })
  app.mount(host)
  cleanups.push(() => app.unmount())
  await flush()
  const input = host.querySelector<HTMLInputElement>('.avatar-edit input[type=file]')!
  Object.defineProperty(input, 'files', {
    value: [new File(['image'], 'photo.png', { type: 'image/png' })],
  })
  input.dispatchEvent(new Event('change'))
  await vi.waitFor(() =>
    expect(request).toHaveBeenCalledWith('api/user/update', {
      avatar_small: 'photo.png',
      avatar_medium: 'photo.png',
      avatar_large: 'photo.png',
    }),
  )
})

it('disables phone and account ID and omits them from profile updates', async () => {
  const profile = {
    uid: '42',
    account_id: 'alice42',
    nickname: 'Alice',
    country_code: '+86',
    phone: '138****5678',
  }
  chat.profile = profile as never
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/user/detail') return profile as never
    return { devices: [] } as never
  })
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () => h(NMessageProvider, null, { default: () => [h(SettingsPanel), h(ActionDialog)] }),
  })
  app.mount(host)
  cleanups.push(() => {
    app.unmount()
    host.remove()
  })
  await flush()
  ;[...host.querySelectorAll<HTMLButtonElement>('button')]
    .find((button) => button.textContent?.includes('编辑资料'))!
    .click()
  await flush()
  const phone = [...document.querySelectorAll<HTMLInputElement>('input')].find(
    (input) => input.value === '+86 138****5678',
  )!
  expect(phone).toBeTruthy()
  expect(phone.disabled).toBe(true)
  const account = [...document.querySelectorAll<HTMLInputElement>('input')].find(
    (input) => input.value === 'alice42',
  )!
  expect(account).toBeTruthy()
  expect(account.disabled).toBe(true)
  // 即使绕过禁用控件修改本地值，也不能将手机号或账号混入资料更新请求。
  actionDialog.values.account_id = 'changed42'
  actionDialog.values.phone = '13800000000'
  actionDialog.values.country_code = '+99'
  expect(await submitAction()).toBe(true)
  const update = request.mock.calls.find(([endpoint]) => endpoint === 'api/user/update')![1]!
  expect(update).not.toHaveProperty('account_id')
  expect(update).not.toHaveProperty('phone')
  expect(update).not.toHaveProperty('country_code')
})

it('renders blocked nickname and avatar from the response and restores contacts before the conversation', async () => {
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(480)
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(480)
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(
    new DOMRect(0, 0, 900, 480),
  )
  const calls: string[] = []
  await configureResources('https://example.com/files')
  chat.profiles['20'] = { uid: '20', nickname: '旧缓存昵称' } as never
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/friend/blocked_list')
      return {
        items: [
          {
            block_id: '1',
            blocked_uid: '20',
            nickname: '黑名单用户昵称',
            avatar_small: 'blocked.png',
          },
        ],
        has_more: false,
      } as never
    if (endpoint === 'api/friend/unblock') calls.push('unblock')
    return { devices: [] } as never
  })
  vi.spyOn(chat, 'loadSocial').mockImplementation(async () => {
    calls.push('social')
    chat.friends = [{ friend_uid: '20', conv_id: '99' }] as never
  })
  vi.spyOn(chat, 'refreshConversations').mockImplementation(async (ids) => {
    expect(ids).toEqual(['99'])
    calls.push('conversation')
  })
  const host = document.createElement('div')
  document.body.append(host)
  const onCard = vi.fn()
  const app = createApp({
    render: () =>
      h(NMessageProvider, null, { default: () => [h(SettingsPanel, { onCard }), h(ActionDialog)] }),
  })
  app.mount(host)
  cleanups.push(() => {
    app.unmount()
    host.remove()
  })
  await flush()
  ;[...host.querySelectorAll<HTMLElement>('.n-tabs-tab')]
    .find((el) => el.textContent?.includes('黑名单'))!
    .click()
  await flush()
  await vi.waitFor(() => expect(host.textContent).toContain('黑名单用户昵称'))
  expect(host.textContent).not.toContain('旧缓存昵称')
  expect(host.querySelector('img[src="https://example.com/files/blocked.png"]')).toBeTruthy()
  host.querySelector<HTMLButtonElement>('.blocked-profile')!.click()
  expect(onCard).toHaveBeenCalledWith('20', 1, {
    display_name: '黑名单用户昵称',
    avatar_small: 'blocked.png',
  })
  ;[...host.querySelectorAll<HTMLButtonElement>('button')]
    .find((button) => button.textContent?.trim() === '移出')!
    .click()
  await flush()
  expect(await submitAction()).toBe(true)
  expect(calls).toEqual(['unblock', 'social', 'conversation'])
  expect(request).toHaveBeenCalledWith('api/friend/unblock', { target_uid: '20' })
})

it('opens a blocked former friend card with the current list profile rather than an older cached profile', async () => {
  await configureResources('https://example.com/files')
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(480)
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(480)
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(
    new DOMRect(0, 0, 900, 480),
  )
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42', session_id: '1' } as never)
  vi.spyOn(chat, 'loadSocial').mockResolvedValue()
  vi.spyOn(chat, 'loadConversations').mockResolvedValue()
  chat.profiles['20'] = { uid: '20', nickname: '旧缓存昵称', avatar_small: 'old.png' }
  let blocked = true
  const calls = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/friend/blocked_list')
      return {
        items: blocked
          ? [{ block_id: '1', blocked_uid: '20', nickname: '当前昵称', avatar_small: 'new.png' }]
          : [],
        has_more: false,
      } as never
    if (endpoint === 'api/friend/relation') return { is_friend: false, blocked } as never
    if (endpoint === 'api/friend/unblock') {
      blocked = false
      return {} as never
    }
    return { devices: [] } as never
  })
  const target = ref<{ id: string; type: ContactCardType; snapshot: ContactCardSnapshot } | null>(
    null,
  )
  const revision = ref(0)
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () =>
      h(NMessageProvider, null, {
        default: () => [
          h(SettingsPanel, {
            refresh: revision.value,
            onCard: (id, type, snapshot) => {
              target.value = { id, type, snapshot }
            },
          }),
          target.value
            ? h(ContactCardDialog, {
                ...target.value,
                onChanged: () => {
                  revision.value++
                },
              })
            : null,
        ],
      }),
  })
  app.mount(host)
  cleanups.push(() => {
    app.unmount()
    host.remove()
  })
  await flush()
  ;[...host.querySelectorAll<HTMLElement>('.n-tabs-tab')]
    .find((el) => el.textContent?.includes('黑名单'))!
    .click()
  await vi.waitFor(() => expect(host.querySelector('.blocked-profile')).not.toBeNull())
  host.querySelector<HTMLButtonElement>('.blocked-profile')!.click()
  await vi.waitFor(() =>
    expect(document.querySelector('.contact-detail-hero h2')?.textContent).toBe('当前昵称'),
  )
  expect(document.querySelector('.contact-detail-hero img')?.getAttribute('src')).toBe(
    'https://example.com/files/new.png',
  )
  expect(document.querySelector('.contact-detail')?.textContent).toContain('移出黑名单')
  expect(
    calls.mock.calls.some(
      ([endpoint]) => endpoint === 'api/user/detail' || endpoint === 'api/friend/detail',
    ),
  ).toBe(false)
  ;[...document.querySelectorAll<HTMLButtonElement>('.contact-detail button')]
    .find((button) => button.textContent?.trim() === '移出黑名单')!
    .click()
  await vi.waitFor(() => expect(host.querySelector('.blocked-profile')).toBeNull())
  await vi.waitFor(() =>
    expect(document.querySelector('.contact-detail')?.textContent).toContain('添加好友'),
  )
  expect(chat.friends).toHaveLength(0)
})
