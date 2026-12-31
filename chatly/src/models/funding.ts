import { reactive, ref } from 'vue'

// 与 pkg/constant/const_wallet.go 的当前资金协议保持一致。
export enum FundingRequestState {
  Unknown = 0,
  Committed = 1,
}
export enum FundingResultCode {
  Invalid = 6001,
  NotInitialized = 6002,
  PasswordRequired = 6003,
  PasswordIncorrect = 6004,
  PasswordLocked = 6005,
  Insufficient = 6006,
  Forbidden = 6007,
  Conflict = 6008,
  Expired = 6009,
  Settled = 6010,
  Processing = 6011,
  Unavailable = 6012,
  Overflow = 6013,
}
export const maximumEnvelopeShares = 200
export const maximumFundingAmountCents = 9_223_372_036_854_775_807n
const payPasswordDigits = 6
export function isPayPassword(value: string): boolean {
  return value.length === payPasswordDigits && /^[0-9]+$/.test(value)
}

export type FundingKind = 'transfer' | 'envelope'
export const fundingDetail = reactive<{ kind: FundingKind; id: string; open: boolean }>({
  kind: 'transfer',
  id: '',
  open: false,
})
export const fundingChanged = ref(0)
export function openFunding(kind: FundingKind, id: string) {
  fundingDetail.kind = kind
  fundingDetail.id = id
  fundingDetail.open = true
}
export function cnyToCents(input: string): string {
  if (!/^(0|[1-9]\d*)(\.\d{1,2})?$/.test(input)) throw new Error('请输入最多两位小数的人民币金额')
  const [whole = '0', fraction = ''] = input.split('.')
  const amount = BigInt(whole) * 100n + BigInt(fraction.padEnd(2, '0'))
  if (amount <= 0n || amount > maximumFundingAmountCents) throw new Error('金额超出允许范围')
  return String(amount)
}
export function formatCny(cents: string | number | undefined): string {
  if (cents === undefined || !/^-?\d+$/.test(String(cents))) return '—'
  const value = BigInt(cents),
    abs = value < 0n ? -value : value
  return `${value < 0n ? '-' : ''}${abs / 100n}.${String(abs % 100n).padStart(2, '0')}`
}
export const transferStatuses: Record<number, string> = {
  1: '待领取',
  2: '已领取',
  3: '退回处理中',
  4: '已退回',
}
export const envelopeStatuses: Record<number, string> = {
  1: '待领取',
  2: '已领完',
  3: '退回处理中',
  4: '已退回',
}
interface FundingRequestBase {
  uid: string
  requestId: string
  amount: string
  remark: string
}
interface FundingConversationRequest extends FundingRequestBase {
  convId: string
  convType: number
  receiverName?: string
}
export type FundingRequest =
  | (FundingRequestBase & { mode: 'recharge' | 'withdraw' })
  | (FundingConversationRequest & { mode: 'transfer'; receiverUid?: string })
  | (FundingConversationRequest & {
      mode: 'envelope'
      envelopeType: number
      totalCount: number
      receiverUids?: string[]
    })
export const currentFundingRequest = ref<FundingRequest | null>(null)
export const fundingActionBusy = ref(false)
// 两个钱包入口共用配额，登录会话变化时废弃旧会话的在途UI状态。
export const fundingActionSession = ref('')
const requestKey = 'chatly.funding.request'
export function readFundingRequest(uid: string): FundingRequest | null {
  try {
    const item = JSON.parse(sessionStorage.getItem(`${requestKey}:${uid}`) || 'null')
    if (
      item?.uid !== uid ||
      !['recharge', 'withdraw', 'transfer', 'envelope'].includes(item.mode) ||
      !/^[0-9a-f-]{36}$/.test(item.requestId) ||
      !/^[1-9]\d*$/.test(item.amount)
    )
      return null
    if (
      (item.mode === 'transfer' || item.mode === 'envelope') &&
      (typeof item.convId !== 'string' ||
        !/^[1-9]\d*$/.test(item.convId) ||
        ![1, 2].includes(item.convType))
    )
      return null
    if (
      item.mode === 'envelope' &&
      (![1, 2].includes(item.envelopeType) ||
        !Number.isInteger(item.totalCount) ||
        item.totalCount < 1 ||
        item.totalCount > maximumEnvelopeShares)
    )
      return null
    return item as FundingRequest
  } catch {
    return null
  }
}
export function saveFundingRequest(request: FundingRequest | null, uid?: string) {
  const owner = request?.uid || uid || currentFundingRequest.value?.uid
  currentFundingRequest.value = request
  if (!owner) return
  // 仅保存原请求的非敏感参数，支付密码永不落本地存储。
  if (request) sessionStorage.setItem(`${requestKey}:${owner}`, JSON.stringify(request))
  else sessionStorage.removeItem(`${requestKey}:${owner}`)
}
