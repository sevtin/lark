// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, nextTick } from 'vue'
import FundingDetailDialog from '../src/components/FundingDetailDialog.vue'
import { api } from '../src/api/client'
import { fundingDetail } from '../src/models/funding'

let stop: (() => void) | undefined
afterEach(() => {
  stop?.()
  stop = undefined
  fundingDetail.open = false
  sessionStorage.clear()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

it('keeps return confirmation focus and actions inside the funding modal', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42', session_id: '100' } as never)
  const calls = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/wallet/transfer_detail')
      return {
        transfer_id: '50',
        sender_uid: '20',
        receiver_uid: '42',
        amount: '100',
        transfer_status: 1,
        can_return: true,
      } as never
    return {} as never
  })
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp(FundingDetailDialog)
  app.mount(host)
  stop = () => app.unmount()
  await nextTick()
  fundingDetail.kind = 'transfer'
  fundingDetail.id = '50'
  fundingDetail.open = true
  await vi.waitFor(() => expect(document.querySelector('.transfer-return')).not.toBeNull())
  document.querySelector<HTMLButtonElement>('.transfer-return')!.click()
  await vi.waitFor(() => expect(document.querySelector('.n-popconfirm__action')).not.toBeNull())
  const [cancel, confirm] = document.querySelectorAll<HTMLButtonElement>('.n-popconfirm__action button')
  cancel!.focus()
  expect(document.activeElement).toBe(cancel)
  confirm!.focus()
  expect(document.activeElement).toBe(confirm)
  confirm!.click()
  await vi.waitFor(() =>
    expect(calls).toHaveBeenCalledWith('api/wallet/return_transfer', { transfer_id: '50' }),
  )
  expect(fundingDetail.open).toBe(true)
})
