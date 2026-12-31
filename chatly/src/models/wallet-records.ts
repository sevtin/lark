import type { dto_red, dto_wallet } from '../api/contracts'
import { formatCny, transferStatuses, envelopeStatuses } from './funding'

export interface WalletRecord {
  id: string
  amount: string
  label: string
  title: string
  createdTs: number
  direction?: 'in' | 'out'
  kind?: 'transfer' | 'envelope'
}

export const walletRecordOptions = [
  { label: '余额明细', value: 'flow' },
  { label: '转账记录', value: 'transfer' },
  { label: '发出红包', value: 'sent' },
  { label: '收到红包', value: 'received' },
  { label: '充值记录', value: 'recharge' },
  { label: '提现记录', value: 'withdrawal' },
] as const
export type WalletRecordCategory = (typeof walletRecordOptions)[number]['value']
const walletFlowLabels: Record<number, string> = {
  1: '红包支出',
  2: '红包收入',
  3: '红包退回',
  4: '余额充值',
  5: '支付退款',
  6: '余额调整',
  7: '余额提现',
  8: '转账支出',
  9: '转账收入',
  10: '转账退回',
}

interface WalletRecordRows {
  flow: dto_wallet.FlowView
  transfer: dto_wallet.TransferView
  sent: dto_red.EnvelopeView
  received: dto_red.ClaimView
  recharge: dto_wallet.RechargeView
  withdrawal: dto_wallet.WithdrawalView
}

export const walletRecordPresenters: {
  [K in WalletRecordCategory]: (row: WalletRecordRows[K], owner: string) => WalletRecord
} = {
  sent: (v) => ({
    id: v.envelope_id,
    amount: v.total_amount,
    title: '发出红包',
    createdTs: v.created_ts,
    label: envelopeStatuses[v.status] || '处理中',
    kind: 'envelope',
  }),
  received: (v) => ({
    id: v.envelope_id,
    amount: v.amount,
    title: '红包收入',
    createdTs: v.claimed_ts,
    direction: 'in',
    label: '已领取',
    kind: 'envelope',
  }),
  flow: (v) => ({
    id: v.flow_id,
    amount: v.balance_delta,
    title: walletFlowLabels[v.biz_type] || '余额变动',
    createdTs: v.created_ts,
    direction: BigInt(v.balance_delta || '0') >= 0n ? 'in' : 'out',
    label: `余额 ¥${formatCny(v.balance_after)}`,
  }),
  recharge: (v) => ({
    id: v.order_id,
    amount: v.amount,
    title: '余额充值',
    createdTs: v.created_ts,
    direction: 'in',
    label: '充值成功',
  }),
  withdrawal: (v) => ({
    id: v.withdrawal_id,
    amount: v.amount,
    title: '余额提现',
    createdTs: v.created_ts,
    direction: 'out',
    label: '提现成功',
  }),
  transfer: (v, owner) => ({
    id: v.transfer_id,
    amount: v.amount,
    title: v.sender_uid === owner ? '转出转账' : '收到转账',
    createdTs: v.created_ts,
    label: v.return_processing ? '退回处理中' : transferStatuses[v.transfer_status] || '处理中',
    kind: 'transfer',
  }),
}
