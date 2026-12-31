import { relationTipText } from './relation-tip'
import type { pb_msg, pb_conversation, dto_user } from '../api/contracts'
export type Message = pb_msg.Message & { recalled_by?: string }
export type Conversation = pb_conversation.ConversationItem & { title?: string; avatar?: string }
export type Profile = Pick<dto_user.UserProfile, 'uid' | 'nickname' | 'avatar_small'> &
  Partial<dto_user.UserProfile>
export interface PendingMessage {
  id: string
  conv_id: string
  conv_type: number
  text: string
  body: string
  msg_type: number
  sent_ts: number
  state: 'queued' | 'sending' | 'accepted' | 'needs_confirmation' | 'failed'
  error?: string
  reply_seq?: string
  visible_uids?: string[]
}
export function bodyOf(message: Pick<Message, 'body'>): Record<string, any> {
  try {
    return JSON.parse(message.body || '{}')
  } catch {
    return { content: message.body }
  }
}
export function preview(message?: Conversation['last']): string {
  if (!message) return '开始一段新的对话'
  if (message.status === 1) return '消息已撤回'
  const relation = relationTipText(message)
  if (relation) return relation
  const body = bodyOf(message)
  if (message.msg_type === 11 && body.operation === 2 && !body.code) return '消息已撤回'
  return (
    body.content ||
    (
      {
        2: '[图片]',
        3: '[语音]',
        4: '[视频]',
        5: `[文件] ${body.file_name || ''}`,
        7: '[聊天记录]',
        8: '[名片]',
        9: '[位置]',
        10: '[链接]',
        11: '[会话通知]',
        12: '[红包]',
        13: '[红包已领取]',
        14: '[红包已退回]',
        15: '[转账]',
        16: '[转账已领取]',
        17: '[转账已退回]',
      } as Record<number, string>
    )[message.msg_type] ||
    '[消息]'
  )
}
export function compareSeq(a: string, b: string) {
  const left = BigInt(a || 0),
    right = BigInt(b || 0)
  return left < right ? -1 : left > right ? 1 : 0
}
function recallOf(message: Message) {
  if (message.msg_type !== 11) return null
  const tip = bodyOf(message)
  if (tip.operation !== 2 || tip.code) return null
  const refSeq = String(tip.ref_seq || message.ref_seq || '')
  if (!/^[1-9]\d*$/.test(refSeq)) return null
  return { refSeq, actor: String(tip.operator_uid || message.sender_uid || '') }
}

/** Merge transport records, retaining recall events for cursors and stale-response protection. */
export function mergeMessages(current: Message[], incoming: Message[]): Message[] {
  const map = new Map(current.map((item) => [item.msg_seq, item]))
  for (const item of incoming) {
    const old = map.get(item.msg_seq)
    if (!old || compareSeq(item.change_seq, old.change_seq) >= 0) map.set(item.msg_seq, item)
  }
  for (const notice of map.values()) {
    const recall = recallOf(notice)
    if (!recall) continue
    const target = map.get(recall.refSeq)
    if (target && compareSeq(notice.change_seq, target.change_seq) >= 0) {
      map.set(target.msg_seq, {
        ...target,
        body: '',
        status: 1,
        change_seq: notice.change_seq,
        recalled_by: recall.actor,
      })
    }
  }
  return [...map.values()].sort((a, b) => compareSeq(a.msg_seq, b.msg_seq))
}

/** Recall is a replacement at ref_seq, never an extra row at the event's newer SEQ. */
export function displayMessages(records: Message[]): Message[] {
  const map = new Map<string, Message>()
  for (const item of records) {
    if (!recallOf(item)) map.set(item.msg_seq, item)
  }
  for (const notice of records) {
    const recall = recallOf(notice)
    if (!recall) continue
    const original = map.get(recall.refSeq)
    if (original && compareSeq(notice.change_seq, original.change_seq) < 0) continue
    map.set(recall.refSeq, {
      ...(original || notice),
      msg_seq: recall.refSeq,
      msg_type: original?.msg_type || 1,
      body: '',
      status: 1,
      change_seq: notice.change_seq,
      recalled_by: recall.actor,
    })
  }
  return [...map.values()].sort((a, b) => compareSeq(a.msg_seq, b.msg_seq))
}

/** Reconcile an authoritative scanned range without dropping a recalled row's original metadata. */
export function reconcileHistory(
  current: Message[],
  incoming: Message[],
  scannedAfter: string,
  scannedEnd: string,
): Message[] {
  const sequences = new Set(incoming.map((message) => message.msg_seq))
  const retains = (message: Message) =>
    compareSeq(message.msg_seq, scannedAfter) <= 0 ||
    compareSeq(message.msg_seq, scannedEnd) > 0 ||
    sequences.has(message.msg_seq)
  const recalled = new Set<string>()
  const removedRecalls = new Set<string>()
  for (const message of current) {
    const recall = recallOf(message)
    if (recall) (retains(message) ? recalled : removedRecalls).add(recall.refSeq)
  }
  for (const message of incoming) {
    const recall = recallOf(message)
    if (recall) recalled.add(recall.refSeq)
  }
  const retained = current.filter(
    (message) =>
      recalled.has(message.msg_seq) ||
      (retains(message) && !(message.status === 1 && removedRecalls.has(message.msg_seq))),
  )
  return mergeMessages(retained, incoming)
}

export function recallLabel(message: Message, uid: string, group = false, actorName = ''): string {
  const actor = message.recalled_by || message.sender_uid
  if (actor === uid) return '你撤回了一条消息'
  const name = actorName || (actor === message.sender_uid ? message.sender_name : '')
  return group && name
    ? `“${name}”撤回了一条消息`
    : group
      ? '一位群成员撤回了一条消息'
      : '对方撤回了一条消息'
}

export function timeLabel(ts?: string | number, full = false): string {
  if (!ts || !Number(ts)) return ''
  const date = new Date(Number(ts))
  return new Intl.DateTimeFormat(
    'zh-CN',
    full
      ? { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' }
      : { hour: '2-digit', minute: '2-digit' },
  ).format(date)
}
export function safeUrl(value?: string): string | undefined {
  if (!value) return undefined
  try {
    const url = new URL(value, location.origin)
    return ['http:', 'https:'].includes(url.protocol) ? url.href : undefined
  } catch {
    return undefined
  }
}
