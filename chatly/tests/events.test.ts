import { expect, it } from 'vitest'
import protobuf from 'protobufjs'
import schema from '../../pkg/proto/pb_event/event.proto?raw'
import { decodeDownstream } from '../src/api/downstream'
import { pb_event } from '../src/api/contracts'

const root = protobuf.parse(schema, { keepCase: true }).root
function frame(type: number, name: string, body: object) {
  const messageType = root.lookupType(`pb_event.${name}`)
  const bytes = messageType.encode(messageType.fromObject(body)).finish()
  return JSON.stringify({
    event_id: '18446744073709551615',
    created_ts: 1000,
    actor_type: 1,
    operator_uid: '10',
    event_type: type,
    body: btoa(String.fromCharCode(...bytes)),
  })
}
it('decodes event protobuf bodies without losing uint64 precision', () => {
  expect(
    decodeDownstream(
      frame(pb_event.EventType.EVENT_TYPE_GROUP_MEMBER_REMOVED, 'GroupMemberRemovedEvent', {
        conv_id: '9007199254740993',
        member_uid: '42',
        member_ver: '18446744073709551615',
      }),
    ),
  ).toEqual({
    kind: 'event',
    event: {
      id: '18446744073709551615',
      kind: 'group_member_removed',
      conv_id: '9007199254740993',
      member_uid: '42',
      member_ver: '18446744073709551615',
    },
  })
  expect(
    decodeDownstream(
      frame(pb_event.EventType.EVENT_TYPE_FRIEND_REQUEST, 'FriendRequestEvent', {
        request_id: '11',
        receiver_uid: '42',
      }),
    ),
  ).toMatchObject({ kind: 'event', event: { kind: 'friend_request', receiver_uid: '42' } })
  expect(
    decodeDownstream(
      frame(pb_event.EventType.EVENT_TYPE_GROUP_REQUEST, 'GroupRequestEvent', {
        request_id: '12',
        conv_id: '9',
      }),
    ),
  ).toMatchObject({ kind: 'event', event: { kind: 'group_request', conv_id: '9' } })
})
it('skips unknown types and rejects invalid protobuf or missing business identity', () => {
  expect(decodeDownstream('{"event_id":"1","event_type":999,"body":"AA=="}')).toBeNull()
  expect(decodeDownstream('{"event_id":"1","event_type":100,"body":"/w=="}')).toBeNull()
  expect(decodeDownstream(frame(100, 'FriendRequestEvent', { request_id: '1' }))).toBeNull()
})

it('decodes direct read watermarks and rejects a mismatched actor', () => {
  const data = frame(pb_event.EventType.EVENT_TYPE_DIRECT_READ, 'DirectReadEvent', {
    conv_id: '9007199254740993',
    uid: '10',
    read_seq: '18446744073709551615',
  })
  expect(decodeDownstream(data)).toMatchObject({
    kind: 'event',
    event: {
      kind: 'direct_read',
      conv_id: '9007199254740993',
      uid: '10',
      read_seq: '18446744073709551615',
    },
  })
  expect(decodeDownstream(data.replace('"operator_uid":"10"', '"operator_uid":"11"'))).toBeNull()
})

it('decodes batch completion without treating target count as success count', () => {
  expect(
    decodeDownstream(
      frame(pb_event.EventType.EVENT_TYPE_BATCH_FORWARD_COMPLETED, 'BatchForwardCompletedEvent', {
        request_uuid: '550e8400-e29b-41d4-a716-446655440000',
        target_count: 100000,
        completed_ts: '1000',
      }),
    ),
  ).toMatchObject({
    kind: 'event',
    event: { kind: 'batch_forward_completed', request_uuid: '550e8400-e29b-41d4-a716-446655440000' },
  })
})
