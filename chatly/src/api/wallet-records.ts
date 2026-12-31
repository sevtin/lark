import { api } from './client'
import {
  walletRecordPresenters,
  type WalletRecord,
  type WalletRecordCategory,
} from '../models/wallet-records'
import type { CursorPage } from '../models/list'

const walletRecordsPageSize = 20

// 时间与ID共同组成分页位置；ID始终保留十进制字符串。
export async function loadWalletRecordPage(
  category: WalletRecordCategory,
  owner: string,
  cursor: string,
): Promise<CursorPage<WalletRecord>> {
  const [beforeTime, beforeID] = cursor.split(':')
  const query = {
    ...(cursor === '0' ? {} : { before_ts: Number(beforeTime), before_id: beforeID }),
    limit: walletRecordsPageSize,
  }
  let page: { next_ts: number; next_id: string; has_more: boolean }
  let items: WalletRecord[] = []
  switch (category) {
    case 'sent': {
      const r = await api.call('api/red/sent_list', query)
      page = r
      items = (r.items || []).map((v) => walletRecordPresenters.sent(v, owner))
      break
    }
    case 'received': {
      const r = await api.call('api/red/received_list', query)
      page = r
      items = (r.items || []).map((v) => walletRecordPresenters.received(v, owner))
      break
    }
    case 'flow': {
      const r = await api.call('api/wallet/flow_list', query)
      page = r
      items = (r.items || []).map((v) => walletRecordPresenters.flow(v, owner))
      break
    }
    case 'recharge': {
      const r = await api.call('api/wallet/recharge_list', query)
      page = r
      items = (r.items || []).map((v) => walletRecordPresenters.recharge(v, owner))
      break
    }
    case 'withdrawal': {
      const r = await api.call('api/wallet/withdrawal_list', query)
      page = r
      items = (r.items || []).map((v) => walletRecordPresenters.withdrawal(v, owner))
      break
    }
    case 'transfer': {
      const r = await api.call('api/wallet/transfer_list', query)
      page = r
      items = (r.items || []).map((v) => walletRecordPresenters.transfer(v, owner))
    }
  }
  return { items, next: `${page.next_ts}:${page.next_id}`, hasMore: page.has_more }
}
