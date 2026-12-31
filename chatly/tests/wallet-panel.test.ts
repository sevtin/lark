// @vitest-environment happy-dom
import './helpers/virtual-layout'
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, nextTick } from 'vue'
import WalletPanel from '../src/components/WalletPanel.vue'
import { api } from '../src/api/client'
import { currentFundingRequest, fundingActionBusy, fundingChanged } from '../src/models/funding'

const cleanups: (() => void)[] = []
afterEach(() => {
  for (const cleanup of cleanups.splice(0).reverse()) cleanup()
  fundingActionBusy.value = false
  currentFundingRequest.value = null
  sessionStorage.clear()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})
const detail = {
  wallet: { balance: '100', frozen_amount: '0' },
  has_pay_password: true,
  can_recharge: true,
}
function mountPanel() {
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp(WalletPanel)
  const instance = app.mount(host)
  const stop = () => app.unmount()
  cleanups.push(stop)
  const vm = (instance as any).$.setupState
  return { host, vm, stop }
}
it('clears the continuation cursor together with records on a funding refresh', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '10', session_id: '100' } as never)
  const calls = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/wallet/detail') return detail as never
    return {
      items: [{ flow_id: '50', balance_delta: '100', balance_after: '100', biz_type: 4 }],
      next_ts: 100,
      next_id: '50',
      has_more: true,
    } as never
  })
  const { vm, host } = mountPanel()
  await vi.waitFor(() => expect(vm.detail).not.toBeNull())
  await vm.loadRecords()
  expect(vm.hasMore).toBe(true)
  fundingChanged.value++
  await nextTick()
  expect(vm.records).toEqual([])
  expect(vm.hasMore).toBe(false)
  expect(host.textContent).not.toContain('加载更多记录')
  await vm.loadRecords()
  expect(calls).toHaveBeenLastCalledWith('api/wallet/flow_list', { limit: 20 })
})
it('ignores a records response started before the page was invalidated', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '10', session_id: '100' } as never)
  let finish!: (value: never) => void
  vi.spyOn(api, 'call').mockImplementation((endpoint) => {
    if (endpoint === 'api/wallet/detail') return Promise.resolve(detail) as never
    return new Promise((resolve) => {
      finish = resolve
    }) as never
  })
  const { vm } = mountPanel()
  await vi.waitFor(() => expect(vm.detail).not.toBeNull())
  const loading = vm.loadRecords()
  fundingChanged.value++
  await nextTick()
  finish({
    items: [{ flow_id: '50', balance_delta: '100', balance_after: '100', biz_type: 4 }],
    next_ts: 100,
    next_id: '50',
    has_more: true,
  } as never)
  await loading
  expect(vm.records).toEqual([])
  expect(vm.hasMore).toBe(false)
})
it('does not carry an in-flight account busy flag into a new login', async () => {
  let session = { uid: '10', session_id: '100' }
  vi.spyOn(api.sessions, 'read').mockImplementation(() => session as never)
  let finish!: (value: never) => void
  vi.spyOn(api, 'call').mockImplementation((endpoint) => {
    if (endpoint === 'api/wallet/detail') return Promise.resolve(detail) as never
    return new Promise((resolve) => {
      finish = resolve
    }) as never
  })
  const first = mountPanel()
  await vi.waitFor(() => expect(first.vm.detail).not.toBeNull())
  first.vm.amount = '1'
  const writing = first.vm.submit()
  expect(fundingActionBusy.value).toBe(true)
  first.stop()
  cleanups.pop()
  session = { uid: '20', session_id: '200' }
  const second = mountPanel()
  await vi.waitFor(() => expect(second.vm.detail).not.toBeNull())
  // 清理在途替身请求后再断言，测试失败也不会留下异步任务。
  const busyAfterLogin = second.vm.busy
  finish({} as never)
  await writing
  expect(busyAfterLogin).toBe(false)
})

it('ignores the old login response while the same user retries in a new session', async () => {
  let session = { uid: '10', session_id: '100' }
  vi.spyOn(api.sessions, 'read').mockImplementation(() => session as never)
  const finishes: ((value: never) => void)[] = []
  vi.spyOn(api, 'call').mockImplementation((endpoint) => {
    if (endpoint === 'api/wallet/detail') return Promise.resolve(detail) as never
    return new Promise((resolve) => {
      finishes.push(resolve)
    }) as never
  })
  const first = mountPanel()
  await vi.waitFor(() => expect(first.vm.detail).not.toBeNull())
  first.vm.amount = '1'
  const writing = first.vm.submit()
  const original = currentFundingRequest.value?.requestId
  first.stop()
  cleanups.pop()
  session = { uid: '10', session_id: '101' }
  const second = mountPanel()
  await vi.waitFor(() => expect(second.vm.detail).not.toBeNull())
  const retrying = second.vm.submit()
  finishes[0]!({} as never)
  await writing
  const busyDuringRetry = fundingActionBusy.value
  const pendingDuringRetry = currentFundingRequest.value?.requestId
  finishes[1]!({} as never)
  await retrying
  expect(busyDuringRetry).toBe(true)
  expect(pendingDuringRetry).toBe(original)
  expect(currentFundingRequest.value).toBeNull()
})

it('keeps the submission confirmation visible after refreshing the balance', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '10', session_id: '100' } as never)
  const calls = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/wallet/detail') return detail as never
    return { request_state: 1, biz_id: '500', status: 1, amount: '100' } as never
  })
  const { vm, host } = mountPanel()
  await vi.waitFor(() => expect(vm.detail).not.toBeNull())
  vm.amount = '1'
  await vm.submit()
  await nextTick()
  expect(calls).toHaveBeenCalledWith(
    'api/wallet/recharge',
    expect.objectContaining({ amount: '100' }),
  )
  expect(host.textContent).toContain('操作已提交，可在资金记录中查询当前结果')
})

it('refreshes money views without clearing the payment form on a wallet event', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '10', session_id: '100' } as never)
  const calls = vi.spyOn(api, 'call').mockResolvedValue(detail as never)
  const { vm } = mountPanel()
  await vi.waitFor(() => expect(vm.detail).not.toBeNull())
  vm.password = '123456'
  vm.oldPassword = '654321'
  vm.newPassword = '456789'
  vm.amount = '12.34'
  fundingChanged.value++
  await nextTick()
  expect(calls).toHaveBeenCalledTimes(2)
  expect(vm.password).toBe('123456')
  expect(vm.oldPassword).toBe('654321')
  expect(vm.newPassword).toBe('456789')
  expect(vm.amount).toBe('12.34')
})

it('uses peer wallet navigation with one exit to settings, without a second back button', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '10', session_id: '100' } as never)
  vi.spyOn(api, 'call').mockResolvedValue(detail as never)
  const { vm, host } = mountPanel()
  await vi.waitFor(() => expect(vm.detail).not.toBeNull())
  vm.openCash('withdraw')
  await nextTick()
  expect(host.querySelectorAll('.wallet-settings-return')).toHaveLength(1)
  expect(host.textContent).not.toContain('返回钱包')
  expect(
    host.querySelector('.wallet-navigation button[aria-current="page"]')?.textContent,
  ).toContain('余额')
  vm.openSecurity()
  await nextTick()
  expect(
    host.querySelector('.wallet-navigation button[aria-current="page"]')?.textContent,
  ).toContain('支付安全')
})
it('requires matching passwords, then returns to the withdrawal draft without submitting it', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '10', session_id: '100' } as never)
  let configured = false
  const calls = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/wallet/detail')
      return { ...detail, has_pay_password: configured, can_recharge: configured } as never
    if (endpoint === 'api/wallet/set_pay_password') {
      configured = true
      return {} as never
    }
    throw new Error('unexpected ' + endpoint)
  })
  const { vm } = mountPanel()
  await vi.waitFor(() => expect(vm.detail).not.toBeNull())
  vm.openCash('withdraw')
  vm.amount = '12.34'
  vm.openSecurity()
  vm.newPassword = '123456'
  vm.confirmPassword = '654321'
  await vm.changePassword()
  expect(vm.error).toContain('两次输入')
  expect(
    calls.mock.calls.filter(([endpoint]) => endpoint === 'api/wallet/set_pay_password'),
  ).toHaveLength(0)
  vm.newPassword = '123456'
  vm.confirmPassword = '123456'
  await vm.changePassword()
  expect(vm.view).toBe('withdraw')
  expect(vm.amount).toBe('12.34')
  expect(vm.note).toBe('支付密码已更新')
  expect(vm.newPassword).toBe('')
  expect(vm.confirmPassword).toBe('')
  expect(calls.mock.calls.some(([endpoint]) => endpoint === 'api/wallet/withdraw')).toBe(false)
})
it('shows bill types, exact money direction and times, and refreshes the visible category on a funding event', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '10', session_id: '100' } as never)
  const calls = vi.spyOn(api, 'call').mockImplementation(async (endpoint) =>
    endpoint === 'api/wallet/detail'
      ? (detail as never)
      : ({
          items: [
            {
              flow_id: '91',
              balance_delta: '-1234',
              balance_after: '9007199254740993',
              biz_type: 8,
              created_ts: 1700000000000,
            },
          ],
          has_more: false,
        } as never),
  )
  const { vm, host } = mountPanel()
  await vi.waitFor(() => expect(vm.detail).not.toBeNull())
  vm.showRecords()
  await vi.waitFor(() => expect(vm.records).toHaveLength(1))
  await nextTick()
  expect(host.textContent).toContain('转账支出')
  expect(host.textContent).toContain('−12.34')
  expect(host.textContent).toContain('90071992547409.93')
  const before = calls.mock.calls.filter(([endpoint]) => endpoint === 'api/wallet/flow_list').length
  fundingChanged.value++
  await vi.waitFor(() =>
    expect(
      calls.mock.calls.filter(([endpoint]) => endpoint === 'api/wallet/flow_list').length,
    ).toBe(before + 1),
  )
})

it('retains loaded records and retries the same composite cursor after a page failure', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '10', session_id: '100' } as never)
  let page = 0
  const calls = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/wallet/detail') return detail as never
    page++
    if (page === 2) throw new Error('网络暂时不可用')
    return {
      items: [
        {
          flow_id: page === 1 ? '100' : '99',
          balance_delta: '100',
          balance_after: '100',
          biz_type: 4,
        },
      ],
      next_ts: 123,
      next_id: '100',
      has_more: page === 1,
    } as never
  })
  const { vm, host } = mountPanel()
  await vi.waitFor(() => expect(vm.detail).not.toBeNull())
  vm.showRecords('flow')
  await vi.waitFor(() => expect(vm.records.length).toBe(1))
  await vm.loadRecords()
  expect(vm.records.map((item: { id: string }) => item.id)).toEqual(['100'])
  expect(vm.recordsError).toBe('网络暂时不可用')
  await vm.loadRecords()
  expect(vm.records.map((item: { id: string }) => item.id)).toEqual(['100', '99'])
  expect(
    calls.mock.calls
      .filter(([endpoint]) => endpoint === 'api/wallet/flow_list')
      .map(([, query]) => query),
  ).toEqual([
    { limit: 20 },
    { limit: 20, before_ts: 123, before_id: '100' },
    { limit: 20, before_ts: 123, before_id: '100' },
  ])
  expect(host.querySelector('.virtual-collection')).not.toBeNull()
})
