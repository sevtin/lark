import { api, ApiError } from './client'
import { FundingResultCode, type FundingRequest } from '../models/funding'

// 明确的业务拒绝允许首次提交释放待确认请求；网络和执行故障继续保留原 UUID。
export function isFundingRejection(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    error.code >= FundingResultCode.Invalid &&
    error.code <= FundingResultCode.Overflow
  )
}

// 所有资金入口复用同一请求适配；原UUID和语义参数重试时保持不变。
export function commitFunding(item: FundingRequest, password: string) {
  switch (item.mode) {
    case 'recharge':
      return api.call('api/wallet/recharge', { request_id: item.requestId, amount: item.amount })
    case 'withdraw':
      return api.call('api/wallet/withdraw', {
        request_id: item.requestId,
        amount: item.amount,
        pay_password: password,
      })
    case 'transfer':
      return api.call('api/wallet/transfer', {
        request_id: item.requestId,
        conv_id: item.convId,
        conv_type: item.convType,
        amount: item.amount,
        remark: item.remark,
        receiver_uid: item.receiverUid,
        pay_password: password,
      })
    case 'envelope':
      return api.call('api/red/send', {
        request_id: item.requestId,
        conv_id: item.convId,
        conv_type: item.convType,
        amount: item.amount,
        total_count: item.totalCount,
        envelope_type: item.envelopeType,
        receiver_type: item.convType === 2 ? (item.receiverUids?.length ? 3 : 2) : 1,
        receiver_uids: item.receiverUids,
        wishing: item.remark,
        pay_password: password,
      })
  }
}
export function queryFunding(item: FundingRequest) {
  if (item.mode === 'envelope') return api.call('api/red/result', { request_id: item.requestId })
  return api.call('api/wallet/result', {
    request_id: item.requestId,
    operation: ({ recharge: 1, withdraw: 2, transfer: 3 } as const)[item.mode],
  })
}
