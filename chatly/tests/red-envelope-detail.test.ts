// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, nextTick } from 'vue'
import FundingDetailDialog from '../src/components/FundingDetailDialog.vue'
import { api } from '../src/api/client'
import { fundingDetail } from '../src/models/funding'
import { chat } from '../src/stores/chat'
let stop: (() => void) | undefined
afterEach(() => {
  stop?.()
  fundingDetail.open = false
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})
const data = {
  envelope: {
    envelope_id: '50',
    sender_uid: '20',
    conv_id: '40',
    wishing: '好运常在',
    status: 2,
    total_amount: '321',
    total_count: 2,
    remaining_amount: '0',
    remaining_count: 0,
    refunded_amount: '0',
    refunded_count: 0,
  },
  conv_type: 2,
  sender_name: '群里的小林',
  sender_avatar: 'sender.png',
  can_claim: false,
  server_ts: 1700000001000,
  my_claim: {
    claim_id: '60',
    envelope_id: '50',
    receiver_uid: '10',
    receiver_name: '我的群昵称',
    receiver_avatar: 'me.png',
    amount: '123',
    claimed_ts: 1700000000000,
  },
  claims: [
    {
      claim_id: '60',
      envelope_id: '50',
      receiver_uid: '10',
      receiver_name: '我的群昵称',
      receiver_avatar: 'me.png',
      amount: '123',
      claimed_ts: 1700000000000,
    },
    {
      claim_id: '61',
      envelope_id: '50',
      receiver_uid: '30',
      receiver_name: '朋友的群昵称',
      receiver_avatar: 'peer.png',
      amount: '198',
      claimed_ts: 1700000001000,
    },
  ],
}
async function mount(packet = data, kind: 'envelope' | 'transfer' = 'envelope') {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '10', session_id: '100' } as never)
  const calls = vi.spyOn(api, 'call').mockResolvedValue(packet as never)
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp(FundingDetailDialog)
  app.mount(host)
  stop = () => app.unmount()
  fundingDetail.id = '50'
  fundingDetail.kind = kind
  fundingDetail.open = true
  await vi.waitFor(() =>
    expect(document.body.textContent).toContain(kind === 'envelope' ? '好运常在' : '来自'),
  )
  return calls
}
it('shows WeChat-like participant rows with avatar, resolved group name, exact amount and time', async () => {
  await mount()
  const panel = document.querySelector('[aria-label="红包领取明细"]')!
  expect(panel.textContent).toContain('已领取 2/2 个')
  expect(panel.textContent).toContain('共 3.21/3.21 元')
  expect(panel.textContent).toContain('我的群昵称')
  expect(panel.textContent).toContain('朋友的群昵称')
  const rows = panel.querySelectorAll('.packet-claim-row')
  expect(rows).toHaveLength(2)
  expect(rows[0]?.textContent).toContain('1.23')
  expect(rows[1]?.textContent).toContain('1.98')
  expect(rows[0]?.querySelector('time')?.getAttribute('datetime')).toBe('2023-11-14T22:13:20.000Z')
  expect(rows[0]?.querySelector('.n-avatar')).toBeTruthy()
  expect(document.body.textContent).toContain('群里的小林')
})
it('can inspect existing claims without claiming the unopened envelope', async () => {
  const packet = {
    ...data,
    can_claim: true,
    my_claim: undefined,
    envelope: {
      ...data.envelope,
      status: 1,
      total_count: 3,
      total_amount: '500',
      remaining_count: 1,
      remaining_amount: '179',
    },
  }
  const calls = await mount(packet as never)
  expect(document.querySelector('[aria-label="拆开红包"]')).toBeTruthy()
  expect(document.querySelector('[aria-label="红包领取明细"]')).toBeNull()
  ;(document.querySelector('.packet-peek') as HTMLButtonElement).click()
  await nextTick()
  expect(document.querySelector('[aria-label="红包领取明细"]')).toBeTruthy()
  expect(document.body.textContent).toContain('领取红包')
  expect(calls.mock.calls.every(([endpoint]) => endpoint === 'api/red/detail')).toBe(true)
})

it('identifies the payer of a group transfer instead of displaying the group title', async () => {
  const originalConversations = chat.conversations
  const originalProfiles = chat.profiles
  try {
    chat.conversations = [
      { conversation: { conv_id: '40', conv_type: 2 }, title: '项目交流群' },
    ] as never
    chat.profiles = { ...originalProfiles, '20': { uid: '20', nickname: '小林' } } as never
    await mount(
      {
        transfer_id: '50',
        sender_uid: '20',
        receiver_uid: '10',
        conv_id: '40',
        amount: '123',
        transfer_status: 1,
      } as never,
      'transfer',
    )
    expect(document.body.textContent).toContain('来自 小林 的转账')
    expect(document.body.textContent).not.toContain('来自 项目交流群 的转账')
  } finally {
    chat.conversations = originalConversations
    chat.profiles = originalProfiles
  }
})
