import { expect, it } from 'vitest'
import { decodeDownstream } from '../src/api/downstream'
import type { pb_msg } from '../src/api/contracts'

const message: pb_msg.Message = {
  conv_id: '9007199254740993',
  conv_type: 2,
  msg_seq: '12',
  srv_msg_id: '18446744073709551615',
  root_seq: '0',
  reply_seq: '0',
  forward_parent_id: '0',
  sender_uid: '42',
  sender_platform: 5,
  sender_name: '',
  sender_avatar: '',
  receiver_uid: '0',
  source: 1,
  msg_type: 1,
  body: '{"content":"hello"}',
  visibility_scope: 0,
  unread_mode: 0,
  status: 0,
  sent_ts: 1780000000000,
  srv_ts: 1780000000000,
  ref_seq: '0',
  change_seq: '12',
}

it('decodes complete messages without coercing decimal IDs and supports nullable client IDs', () => {
  for (const cli_msg_id of [undefined, null, 'request-id']) {
    const value = { ...message, cli_msg_id }
    expect(decodeDownstream(JSON.stringify({ ...value, body: btoa(value.body) }))).toEqual({
      kind: 'message',
      message: JSON.parse(JSON.stringify(value)),
    })
  }
})

it('preserves the full uint64 range of the client send timestamp', () => {
  const frame = JSON.stringify({ ...message, body: btoa(message.body) })
  const timestamp = '"sent_ts":1780000000000'
  expect(decodeDownstream(frame.replace(timestamp, '"sent_ts":18446744073709551615'))).toEqual({
    kind: 'message',
    message: { ...message, sent_ts: '18446744073709551615' },
  })
  expect(decodeDownstream(frame.replace(timestamp, '"sent_ts":18446744073709551616'))).toBeNull()
})

it('rejects malformed and partial frames before application callbacks run', () => {
  for (const value of [
    null,
    [],
    { conv_id: '90' },
    { ...message, msg_seq: 12 },
    { ...message, body: {} },
    { ...message, change_seq: '18446744073709551616' },
    { ...message, sent_ts: -1 },
    { ...message, srv_ts: 9007199254740992 },
  ])
    expect(decodeDownstream(JSON.stringify(value))).toBeNull()
  expect(decodeDownstream('{bad json')).toBeNull()
  expect(decodeDownstream(new Uint8Array([1, 2]))).toBeNull()
})

it('distinguishes application control frames from message data', () => {
  for (const kind of ['PING', 'PONG', 'CLOSE']) expect(decodeDownstream(kind)).toEqual({ kind })
  expect(decodeDownstream('{"method":"KICK","data":{"code":1403}}')).toEqual({ kind: 'KICK' })
  expect(decodeDownstream('{"method":"unknown"}')).toBeNull()
})
