import protobuf from 'protobufjs'
import schema from '../../../pkg/proto/pb_event/event.proto?raw'
import { pb_event } from './contracts'

const root = protobuf.parse(schema, { keepCase: true }).root
const eventTypes = new Map<number, string>([
  [pb_event.EventType.EVENT_TYPE_WALLET_CHANGED, 'WalletChangedEvent'],
  [pb_event.EventType.EVENT_TYPE_BATCH_FORWARD_COMPLETED, 'BatchForwardCompletedEvent'],
  [pb_event.EventType.EVENT_TYPE_DIRECT_READ, 'DirectReadEvent'],
  [pb_event.EventType.EVENT_TYPE_FRIEND_REQUEST, 'FriendRequestEvent'],
  [pb_event.EventType.EVENT_TYPE_GROUP_REQUEST, 'GroupRequestEvent'],
  [pb_event.EventType.EVENT_TYPE_GROUP_MEMBER_REMOVED, 'GroupMemberRemovedEvent'],
])

export type EventNotice =
  | { id: string; kind: 'wallet_changed'; uid: string }
  | { id: string; kind: 'batch_forward_completed'; request_uuid: string }
  | { id: string; kind: 'direct_read'; conv_id: string; uid: string; read_seq: string }
  | { id: string; kind: 'friend_request'; request_id: string; receiver_uid: string }
  | { id: string; kind: 'group_request'; request_id: string; conv_id: string }
  | {
      id: string
      kind: 'group_member_removed'
      conv_id: string
      member_uid: string
      member_ver: string
    }

function id(value: unknown): value is string {
  return (
    typeof value === 'string' &&
    /^[1-9][0-9]*$/.test(value) &&
    BigInt(value) <= 18446744073709551615n
  )
}

// Decode the authoritative proto with protobufjs; unsupported events are skipped.
export function decodeEvent(value: Record<string, unknown>): EventNotice | null {
  const type = eventTypes.get(value.event_type as number)
  if (
    !type ||
    !id(value.event_id) ||
    typeof value.body !== 'string' ||
    !Number.isSafeInteger(value.created_ts) ||
    (value.created_ts as number) < 0 ||
    !Number.isInteger(value.actor_type) ||
    (value.actor_type as number) < pb_event.ActorType.ACTOR_TYPE_USER ||
    (value.actor_type as number) > pb_event.ActorType.ACTOR_TYPE_SERVICE ||
    typeof value.operator_uid !== 'string' ||
    !/^(0|[1-9][0-9]*)$/.test(value.operator_uid) ||
    BigInt(value.operator_uid) > 18446744073709551615n
  )
    return null
  try {
    const bytes = Uint8Array.from(atob(value.body), (char) => char.charCodeAt(0))
    const messageType = root.lookupType(`pb_event.${type}`)
    const body = messageType.toObject(messageType.decode(bytes), { longs: String, defaults: true })
    if (value.event_type === pb_event.EventType.EVENT_TYPE_WALLET_CHANGED && id(body.uid))
      return { id: value.event_id, kind: 'wallet_changed', uid: body.uid }
    if (
      value.event_type === pb_event.EventType.EVENT_TYPE_BATCH_FORWARD_COMPLETED &&
      typeof body.request_uuid === 'string' &&
      /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(body.request_uuid) &&
      Number.isInteger(body.target_count) &&
      Number(body.target_count) > 0 &&
      Number(body.target_count) <= 100000
    )
      return {
        id: value.event_id,
        kind: 'batch_forward_completed',
        request_uuid: body.request_uuid,
      }
    if (
      value.event_type === pb_event.EventType.EVENT_TYPE_DIRECT_READ &&
      id(body.conv_id) &&
      id(body.uid) &&
      id(body.read_seq) &&
      body.uid === value.operator_uid
    )
      return {
        id: value.event_id,
        kind: 'direct_read',
        conv_id: body.conv_id,
        uid: body.uid,
        read_seq: body.read_seq,
      }
    if (
      value.event_type === pb_event.EventType.EVENT_TYPE_FRIEND_REQUEST &&
      id(body.request_id) &&
      id(body.receiver_uid)
    )
      return {
        id: value.event_id,
        kind: 'friend_request',
        request_id: body.request_id,
        receiver_uid: body.receiver_uid,
      }
    if (
      value.event_type === pb_event.EventType.EVENT_TYPE_GROUP_REQUEST &&
      id(body.request_id) &&
      id(body.conv_id)
    )
      return {
        id: value.event_id,
        kind: 'group_request',
        request_id: body.request_id,
        conv_id: body.conv_id,
      }
    if (
      value.event_type === pb_event.EventType.EVENT_TYPE_GROUP_MEMBER_REMOVED &&
      id(body.conv_id) &&
      id(body.member_uid) &&
      id(body.member_ver)
    )
      return {
        id: value.event_id,
        kind: 'group_member_removed',
        conv_id: body.conv_id,
        member_uid: body.member_uid,
        member_ver: body.member_ver,
      }
  } catch {
    return null
  }
  return null
}
