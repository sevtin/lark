// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { api } from '../src/api/client'
import { loadWalletRecordPage } from '../src/api/wallet-records'
import { walletRecordOptions } from '../src/models/wallet-records'

afterEach(() => vi.restoreAllMocks())

it.each(walletRecordOptions)(
  'loads the $label category using its current endpoint',
  async ({ value }) => {
    const calls = vi.spyOn(api, 'call').mockResolvedValue({
      items: null,
      next_ts: 0,
      next_id: '0',
      has_more: false,
    } as never)
    const page = await loadWalletRecordPage(value, '10', '0')
    const endpoints = {
      flow: 'api/wallet/flow_list',
      transfer: 'api/wallet/transfer_list',
      sent: 'api/red/sent_list',
      received: 'api/red/received_list',
      recharge: 'api/wallet/recharge_list',
      withdrawal: 'api/wallet/withdrawal_list',
    }
    expect(calls).toHaveBeenCalledWith(endpoints[value], { limit: 20 })
    expect(page.items).toEqual([])
    expect(page.hasMore).toBe(false)
  },
)

it('preserves the complete time/ID cursor and signed amounts beyond Number precision', async () => {
  const id = '9007199254740993'
  const calls = vi.spyOn(api, 'call').mockResolvedValue({
    items: [
      {
        flow_id: id,
        balance_delta: '-9007199254740993',
        balance_after: '100',
        biz_type: 8,
        created_ts: 123,
      },
    ],
    next_ts: 123,
    next_id: id,
    has_more: true,
  } as never)
  const first = await loadWalletRecordPage('flow', '10', '0')
  expect(first.items[0]).toMatchObject({
    id,
    amount: '-9007199254740993',
    direction: 'out',
    title: '转账支出',
    label: '余额 ¥1.00',
  })
  await loadWalletRecordPage('flow', '10', first.next)
  expect(calls).toHaveBeenLastCalledWith('api/wallet/flow_list', {
    limit: 20,
    before_ts: 123,
    before_id: id,
  })
})

it('projects transfer direction for its viewer and keeps the server return state', async () => {
  vi.spyOn(api, 'call').mockResolvedValue({
    items: [
      {
        transfer_id: '50',
        sender_uid: '10',
        amount: '100',
        transfer_status: 1,
        return_processing: true,
      },
    ],
    next_ts: 0,
    next_id: '0',
    has_more: false,
  } as never)
  const sender = await loadWalletRecordPage('transfer', '10', '0')
  const receiver = await loadWalletRecordPage('transfer', '20', '0')
  expect(sender.items[0]).toMatchObject({
    title: '转出转账',
    label: '退回处理中',
    kind: 'transfer',
  })
  expect(receiver.items[0]?.title).toBe('收到转账')
})
