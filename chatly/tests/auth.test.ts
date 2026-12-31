// @vitest-environment happy-dom
import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, defineComponent, h, nextTick } from 'vue'
import { NMessageProvider } from 'naive-ui'
import AuthView from '../src/views/AuthView.vue'
import { api } from '../src/api/client'
const Host = defineComponent({
  setup: () => () => h(NMessageProvider, null, { default: () => h(AuthView) }),
})
const cleanups: (() => void)[] = []
function mount() {
  const container = document.createElement('div')
  document.body.append(container)
  const app = createApp(Host)
  app.mount(container)
  cleanups.push(() => {
    app.unmount()
    container.remove()
  })
  return container
}
function button(container: HTMLElement, label: string) {
  return [...container.querySelectorAll('button')].find(
    (element) => element.textContent?.trim() === label,
  )!
}
async function flush() {
  await nextTick()
  await new Promise((resolve) => setTimeout(resolve, 0))
  await nextTick()
}
afterEach(() => {
  cleanups.splice(0).forEach((cleanup) => cleanup())
  vi.restoreAllMocks()
})
describe('authentication interaction', () => {
  it('defaults to phone sign-in and exposes the selected login method', async () => {
    const container = mount()
    const methods = container.querySelector('[aria-label="登录方式"]')!
    expect([...methods.querySelectorAll('button')].map((item) => item.textContent?.trim())).toEqual(
      ['手机号登录', '账号登录'],
    )
    expect(button(container, '手机号登录').getAttribute('aria-pressed')).toBe('true')
    expect(container.querySelector('input[placeholder="输入手机号"]')).not.toBeNull()
    button(container, '账号登录').click()
    await flush()
    expect(button(container, '账号登录').getAttribute('aria-pressed')).toBe('true')
    expect(button(container, '手机号登录').getAttribute('aria-pressed')).toBe('false')
    expect(container.querySelector('input[placeholder="输入账号"]')).not.toBeNull()
  })
  it('switches to registration and back without losing form context', async () => {
    const container = mount()
    expect(container.textContent).toContain('很高兴，再次见到你')
    button(container, '立即注册').click()
    await flush()
    expect(container.textContent).toContain('从一句你好开始')
    expect(container.querySelector('input[placeholder="输入短信验证码"]')).not.toBeNull()
    button(container, '返回登录').click()
    await flush()
    expect(container.querySelector('input[placeholder="输入手机号"]')).not.toBeNull()
  })
  it('submits a numeric account entry as a phone identity', async () => {
    const request = vi.spyOn(api, 'call').mockRejectedValue(new Error('test response'))
    const container = mount()
    button(container, '账号登录').click()
    await flush()
    const identity = container.querySelector<HTMLInputElement>('input[placeholder="输入账号"]')!
    identity.value = '13900000001'
    identity.dispatchEvent(new Event('input', { bubbles: true }))
    const password = container.querySelector<HTMLInputElement>('input[type="password"]')!
    password.value = 'test-password'
    password.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    container
      .querySelector('form')!
      .dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flush()
    expect(request).toHaveBeenCalledWith(
      'open/user/sign_in',
      expect.objectContaining({ country_code: '+86', phone: '13900000001' }),
    )
    expect(request.mock.calls[0]![1]).not.toHaveProperty('account_id')
    expect(request.mock.calls[0]![1]).toHaveProperty(
      'password',
      expect.stringMatching(/^[0-9a-f]{32}$/),
    )
    expect((request.mock.calls[0]![1] as { password: string }).password).not.toBe('test-password')
  })
  it('validates before contacting the gateway', async () => {
    const request = vi.spyOn(api, 'call'),
      container = mount()
    container
      .querySelector('form')!
      .dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flush()
    expect(container.textContent).toContain('密码长度应为 8～72 字节')
    expect(request).not.toHaveBeenCalled()
  })
})
