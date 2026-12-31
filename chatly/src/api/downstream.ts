import { decode } from './client'
import { decodeEvent, type EventNotice } from './events'
import type { pb_msg } from './contracts'

type Check = (value: unknown) => boolean
const text: Check = (value) => typeof value === 'string'
const integer: Check = (value) =>
  typeof value === 'number' && Number.isSafeInteger(value) && value >= 0
const decimal: Check = (value) =>
  typeof value === 'string' &&
  /^(0|[1-9][0-9]{0,19})$/.test(value) &&
  BigInt(value) <= 18446744073709551615n
const sentTimestamp: Check = (value) =>
  integer(value) || (decimal(value) && !Number.isSafeInteger(Number(value)))

// Complete top-level shape, checked against the generated contract at compile time.
// Body contents and application permissions remain the service's responsibility.
const messageFields: Record<keyof pb_msg.Message, Check> = {
  conv_id: decimal,
  conv_type: integer,
  msg_seq: decimal,
  srv_msg_id: decimal,
  cli_msg_id: (value) => value === undefined || value === null || text(value),
  root_seq: decimal,
  reply_seq: decimal,
  forward_parent_id: decimal,
  sender_uid: decimal,
  sender_platform: integer,
  sender_name: text,
  sender_avatar: text,
  receiver_uid: decimal,
  source: integer,
  msg_type: integer,
  body: text,
  visibility_scope: integer,
  unread_mode: integer,
  status: integer,
  sent_ts: sentTimestamp,
  srv_ts: integer,
  ref_seq: decimal,
  change_seq: decimal,
}

const checks = Object.entries(messageFields)

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}
function isMessage(value: unknown): value is pb_msg.Message {
  return record(value) && checks.every(([field, check]) => check(value[field]))
}

export type DownstreamFrame =
  | { kind: 'PING' | 'PONG' | 'CLOSE' | 'KICK' }
  | { kind: 'message'; message: pb_msg.Message }
  | { kind: 'event'; event: EventNotice }

/** Parses protocol frames without running application callbacks. */
export function decodeDownstream(data: unknown): DownstreamFrame | null {
  if (typeof data !== 'string') return null
  if (data === 'PING' || data === 'PONG' || data === 'CLOSE') return { kind: data }
  let value: unknown
  try {
    value = decode(data)
  } catch {
    return null
  }
  if (record(value) && value.method === 'KICK') return { kind: 'KICK' }
  if (record(value) && 'event_type' in value) {
    const event = decodeEvent(value)
    return event ? { kind: 'event', event } : null
  }
  return isMessage(value) ? { kind: 'message', message: value } : null
}
