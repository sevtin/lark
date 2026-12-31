// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, nextTick } from 'vue'
import FundingComposeDialog from '../src/components/FundingComposeDialog.vue'
import { api, ApiError } from '../src/api/client'
import {
  currentFundingRequest,
  fundingActionBusy,
  fundingActionSession,
  saveFundingRequest,
} from '../src/models/funding'
let stop: (() => void) | undefined
const wallet = { wallet: { balance: '10000' }, has_pay_password: true, can_recharge: true }
afterEach(() => {
  stop?.()
  currentFundingRequest.value = null
  fundingActionBusy.value = false
  fundingActionSession.value = ''
  sessionStorage.clear()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})
function mount(kind: 'transfer' | 'envelope', group = false) {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '10', session_id: '100' } as never)
  const root = document.createElement('div')
  document.body.append(root)
  const app = createApp(FundingComposeDialog, {
    kind,
    convId: '30',
    convType: group ? 2 : 1,
    peerName: '小林',
  })
  const instance = app.mount(root)
  stop = () => app.unmount()
  return (instance as any).$.setupState
}
it('accepts real input events for group count, amount and wishing while the wallet loads', async () => {
  let finish!: (v: never) => void
  vi.spyOn(api, 'call').mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = resolve
      }) as never,
  )
  const vm = mount('envelope', true)
  // 钱包加载和其他资金入口的处理中状态都不能禁止草稿输入。
  fundingActionBusy.value = true
  await nextTick()
  for (const [placeholder, value, field] of [
    ['红包个数（1—200）', '3', 'count'],
    ['0.00', '12.34', 'amount'],
    ['恭喜发财，大吉大利', '生日快乐', 'remark'],
  ]) {
    const input = document.querySelector(`input[placeholder="${placeholder}"]`) as HTMLInputElement
    expect(input.disabled).toBe(false)
    input.focus()
    expect(document.activeElement).toBe(input)
    input.value = value!
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    expect(vm[field!]).toBe(value)
  }
  finish(wallet as never)
  await nextTick()
})
it('confirms a private transfer before paying and sends exact cents', async () => {
  const calls = vi
    .spyOn(api, 'call')
    .mockImplementation(async (endpoint) =>
      endpoint === 'api/wallet/detail'
        ? (wallet as never)
        : ({ request_state: 1, biz_id: '500' } as never),
    )
  const vm = mount('transfer')
  await vi.waitFor(() => expect(vm.wallet).not.toBeNull())
  vm.amount = '12.34'
  vm.remark = '午饭'
  vm.prepare()
  expect(vm.stage).toBe('pay')
  expect(calls).toHaveBeenCalledTimes(1)
  vm.password = '123456'
  await vm.pay()
  expect(calls).toHaveBeenCalledWith(
    'api/wallet/transfer',
    expect.objectContaining({ conv_type: 1, amount: '1234', remark: '午饭' }),
  )
  expect(vm.stage).toBe('done')
  expect(currentFundingRequest.value).toBeNull()
  expect(sessionStorage.getItem('chatly.funding.request:10')).toBeNull()
})
it('calculates ordinary group packets from per-share amount and count', async () => {
  vi.spyOn(api, 'call').mockResolvedValue(wallet as never)
  const vm = mount('envelope', true)
  await vi.waitFor(() => expect(vm.wallet).not.toBeNull())
  vm.amount = '1.23'
  vm.count = '3'
  vm.envelopeType = 1
  vm.prepare()
  expect(vm.stage).toBe('pay')
  expect(vm.prepared.amount).toBe('369')
  expect(vm.prepared.totalCount).toBe(3)
})
it('keeps an unresolved original group request unchanged when queried', async () => {
  saveFundingRequest({
    uid: '10',
    mode: 'envelope',
    requestId: '00000000-0000-4000-8000-000000000001',
    convId: '30',
    convType: 2,
    amount: '300',
    totalCount: 3,
    envelopeType: 2,
    remark: '好运',
  })
  const calls = vi
    .spyOn(api, 'call')
    .mockImplementation(async (endpoint) =>
      endpoint === 'api/wallet/detail' ? (wallet as never) : ({ request_state: 0 } as never),
    )
  const vm = mount('envelope', true)
  await vi.waitFor(() => expect(vm.wallet).not.toBeNull())
  await vm.checkResult()
  expect(currentFundingRequest.value?.amount).toBe('300')
  expect(vm.stage).toBe('pay')
  expect(calls).toHaveBeenCalledWith('api/red/result', {
    request_id: '00000000-0000-4000-8000-000000000001',
  })
})

it('sends an exclusive group packet to one selected member as a single share', async () => {
  const calls = vi
    .spyOn(api, 'call')
    .mockImplementation(async (endpoint) =>
      endpoint === 'api/wallet/detail'
        ? (wallet as never)
        : ({ request_state: 1, envelope_id: '600' } as never),
    )
  const vm = mount('envelope', true)
  await vi.waitFor(() => expect(vm.wallet).not.toBeNull())
  vm.packetStyle = 3
  vm.receivers = [{ uid: '20', name: '小王' }]
  vm.amount = '6.66'
  vm.prepare()
  expect(vm.prepared.totalCount).toBe(1)
  expect(vm.prepared.receiverUids).toEqual(['20'])
  vm.password = '123456'
  await vm.pay()
  expect(calls).toHaveBeenCalledWith(
    'api/red/send',
    expect.objectContaining({
      receiver_type: 3,
      receiver_uids: ['20'],
      total_count: 1,
      amount: '666',
    }),
  )
})
it.each(['transfer', 'envelope'] as const)(
  'retires the restored %s confirmation when the original window finishes after reopening',
  async (kind) => {
    let finish!: (value: never) => void
    const calls = vi.spyOn(api, 'call').mockImplementation((endpoint) =>
      endpoint === 'api/wallet/detail'
        ? (Promise.resolve(wallet) as never)
        : (new Promise((resolve) => {
            finish = resolve
          }) as never),
    )
    const first = mount(kind)
    await vi.waitFor(() => expect(first.wallet).not.toBeNull())
    first.amount = '1.23'
    first.prepare()
    first.password = '123456'
    const writing = first.pay()
    stop!()
    stop = undefined
    const restored = mount(kind)
    await vi.waitFor(() => expect(restored.wallet).not.toBeNull())
    expect(restored.stage).toBe('pay')
    finish(
      (kind === 'envelope'
        ? { request_state: 1, envelope_id: '500' }
        : { request_state: 1, biz_id: '500' }) as never,
    )
    await writing
    await nextTick()
    expect(restored.stage).toBe('edit')
    expect(restored.amount).toBe('')
    expect(restored.prepared).toBeNull()
    expect(
      calls.mock.calls.filter(
        ([endpoint]) => endpoint === (kind === 'envelope' ? 'api/red/send' : 'api/wallet/transfer'),
      ),
    ).toHaveLength(1)
  },
)

it('keeps the current confirmation editable after its own password rejection', async () => {
  vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/wallet/detail') return wallet as never
    throw new ApiError(6004, '支付密码错误')
  })
  const vm = mount('transfer')
  await vi.waitFor(() => expect(vm.wallet).not.toBeNull())
  vm.amount = '1.23'
  vm.prepare()
  vm.password = '654321'
  await vm.pay()
  await nextTick()
  expect(vm.stage).toBe('pay')
  expect(vm.amount).toBe('1.23')
  expect(vm.error).toBe('支付密码错误')
})
