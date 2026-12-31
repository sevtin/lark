import { pb_history, pb_msg } from '../api/contracts'
import { bodyOf, compareSeq } from './chat'
import type { MessageRemote } from './message-remote'
import type { MessageAuditSnapshot } from './message-store'
import type { MessageSyncService } from './message-sync'

export const messageAuditLimits = { pageSize: 100, maxPages: 1000, maxRecords: 100000 } as const
export enum MessageAuditDifference {
  Missing = 'missing',
  Extra = 'extra',
  Changed = 'changed',
}
export interface MessageAuditIssue {
  seq: string
  kind: MessageAuditDifference
  fields: string[]
}
export interface MessageAuditProgress {
  pages: number
  messages: number
}
export interface MessageAuditResult {
  serverCount: number
  localCount: number
  updatedCount: number
  holes: number
  localEventSeq: string
  serverEventSeq: string
  issues: MessageAuditIssue[]
}
interface AuditRepository {
  auditSnapshot(convID: string, maxRecords: number): Promise<MessageAuditSnapshot>
}
const fields = [
  'conv_id',
  'conv_type',
  'msg_seq',
  'srv_msg_id',
  'cli_msg_id',
  'root_seq',
  'reply_seq',
  'forward_parent_id',
  'sender_uid',
  'sender_platform',
  'sender_name',
  'sender_avatar',
  'receiver_uid',
  'source',
  'msg_type',
  'body',
  'visibility_scope',
  'unread_mode',
  'status',
  'sent_ts',
  'srv_ts',
  'ref_seq',
  'change_seq',
] as const satisfies readonly (keyof pb_msg.Message)[]
const changedFields = (a: pb_msg.Message, b: pb_msg.Message) =>
  fields.filter((field) => String(a[field] ?? '') !== String(b[field] ?? ''))
const samePosition = (a: pb_history.ReadPosition, b: pb_history.ReadPosition) =>
  a.server_epoch === b.server_epoch &&
  a.access_fingerprint === b.access_fingerprint &&
  a.observed_event_seq === b.observed_event_seq &&
  a.history_lower_seq === b.history_lower_seq &&
  a.current_msg_seq === b.current_msg_seq

/** Recall metadata may remain only after its body and display eligibility are removed. */
export function compareMessageSnapshot(
  local: MessageAuditSnapshot,
  server: pb_msg.Message[],
  position: pb_history.ReadPosition,
): MessageAuditResult {
  const lower = BigInt(position.history_lower_seq)
  const visible = new Map(
    local.records
      .filter(
        (row) =>
          row.message &&
          !row.personalDeleted &&
          !row.needsReconcile &&
          row.availability === pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE &&
          BigInt(row.seq) > lower,
      )
      .map((row) => [row.seq, row.message!]),
  )
  const authoritative = new Map(server.map((message) => [message.msg_seq, message]))
  const origins = new Set(
    server
      .filter((message) => {
        if (
          message.msg_type !== pb_msg.MsgType.MSG_TYPE_OPERATION_TIP ||
          !message.ref_seq ||
          message.ref_seq === '0'
        )
          return false
        const body = bodyOf(message)
        return body.operation === pb_msg.MsgOperation.MSG_OPERATION_RECALL && !body.code
      })
      .map((message) => message.ref_seq),
  )
  const issues: MessageAuditIssue[] = []
  for (const message of server) {
    const saved = visible.get(message.msg_seq)
    if (!saved)
      issues.push({ seq: message.msg_seq, kind: MessageAuditDifference.Missing, fields: [] })
    else {
      const changed = changedFields(saved, message)
      if (changed.length)
        issues.push({ seq: message.msg_seq, kind: MessageAuditDifference.Changed, fields: changed })
    }
  }
  for (const [seq] of visible)
    if (!authoritative.has(seq))
      issues.push({ seq, kind: MessageAuditDifference.Extra, fields: [] })
  // Unavailable origins bypass the visible-record comparison, but must not retain body.
  for (const row of local.records)
    if (
      origins.has(row.seq) &&
      BigInt(row.seq) > lower &&
      !authoritative.has(row.seq) &&
      !visible.has(row.seq) &&
      row.message?.body
    )
      issues.push({ seq: row.seq, kind: MessageAuditDifference.Changed, fields: ['body'] })
  issues.sort((a, b) => compareSeq(a.seq, b.seq))
  return {
    serverCount: server.length,
    localCount: visible.size,
    updatedCount: 0,
    holes: local.holes.length,
    localEventSeq: local.state?.eventSeq || '0',
    serverEventSeq: position.observed_event_seq,
    issues,
  }
}

/** Synchronizes only the requested conversation through the existing durable history path. */
export class MessageAuditService {
  constructor(
    readonly remote: MessageRemote,
    readonly repository: AuditRepository,
    readonly sync: Pick<MessageSyncService, 'request' | 'history'>,
  ) {}
  async run(
    convID: string,
    convType: number,
    checkCurrent: () => void,
    progress: (value: MessageAuditProgress) => void = () => {},
  ): Promise<MessageAuditResult> {
    checkCurrent()
    const before = await this.repository.auditSnapshot(convID, messageAuditLimits.maxRecords)
    checkCurrent()
    await this.sync.request(convID, convType, true)
    const server: pb_msg.Message[] = []
    const seen = new Set<string>()
    const cursors = new Set<string>()
    let cursor = '',
      position: pb_history.ReadPosition | undefined
    for (let pageIndex = 0; ; pageIndex++) {
      checkCurrent()
      if (pageIndex >= messageAuditLimits.maxPages)
        throw new Error('超过单次检查页数上限，未完成对比')
      const page = await this.sync.history(convID, convType, {
        cursor,
        limit: messageAuditLimits.pageSize,
        include_peer_read: false,
      })
      checkCurrent()
      if (position && !samePosition(position, page.position))
        throw new Error('检查期间消息或读取权限发生变化，请重新检查')
      position = page.position
      for (const message of page.items || []) {
        if (message.conv_id !== convID || seen.has(message.msg_seq))
          throw new Error('服务端历史包含会话不匹配或重复位置，未完成对比')
        seen.add(message.msg_seq)
        server.push(message)
      }
      if (server.length > messageAuditLimits.maxRecords)
        throw new Error('消息超过单次检查上限，未完成对比')
      progress({ pages: pageIndex + 1, messages: server.length })
      if (!page.has_more) break
      if (!page.next_cursor || cursors.has(page.next_cursor))
        throw new Error('服务端历史游标未推进')
      cursor = page.next_cursor
      cursors.add(cursor)
    }
    const local = await this.repository.auditSnapshot(convID, messageAuditLimits.maxRecords)
    checkCurrent()
    const probe = await this.remote.call('api/history/list', {
      conv_id: convID,
      conv_type: convType,
      limit: 1,
      include_peer_read: false,
    })
    checkCurrent()
    if (!samePosition(position!, probe.position))
      throw new Error('检查期间消息或读取权限发生变化，请重新检查')
    const after = await this.repository.auditSnapshot(convID, messageAuditLimits.maxRecords)
    checkCurrent()
    if (JSON.stringify(local) !== JSON.stringify(after))
      throw new Error('检查期间本地消息发生变化，请重新检查')
    if (
      !local.state ||
      local.state.epoch !== position!.server_epoch ||
      local.state.fingerprint !== position!.access_fingerprint ||
      local.state.lower !== position!.history_lower_seq
    )
      throw new Error('本地消息与服务端读取范围不一致，请重新检查')
    const result = compareMessageSnapshot(local, server, position!)
    const previous = new Map(
      before.records
        .filter(
          (r) =>
            r.message &&
            !r.personalDeleted &&
            !r.needsReconcile &&
            r.availability === pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE,
        )
        .map((r) => [r.seq, r.message!]),
    )
    result.updatedCount = server.filter(
      (m) => !previous.has(m.msg_seq) || changedFields(previous.get(m.msg_seq)!, m).length,
    ).length
    return result
  }
}
