import { describe, it, expect } from 'vitest'
import { mergeMessages, preview, type Message } from '../src/models/chat'
const message = (msg_seq: string, change_seq: string, body = 'hello') =>
  ({
    msg_seq,
    change_seq,
    body: JSON.stringify({ content: body }),
    msg_type: 1,
    status: 0,
  }) as Message
describe('message reconciliation', () => {
  it('orders SEQs above the JavaScript integer limit and deduplicates', () => {
    const result = mergeMessages(
      [message('9007199254740993', '1')],
      [message('9007199254740992', '1'), message('9007199254740993', '1')],
    )
    expect(result.map((m) => m.msg_seq)).toEqual(['9007199254740992', '9007199254740993'])
  })
  it('prevents stale history or duplicate delivery from restoring a recalled body', () => {
    const recalled = { ...message('7', '20', ''), status: 1 }
    const result = mergeMessages([recalled], [message('7', '19', 'secret')])
    expect(result[0]).toBe(recalled)
    expect(preview(result[0])).toBe('消息已撤回')
  })
  it('applies persisted recall notices to an already loaded message', () => {
    const notice = {
      ...message('8', '22'),
      msg_type: 11,
      body: JSON.stringify({ operation: 2, ref_seq: '7' }),
    }
    const result = mergeMessages([message('7', '2', 'private body')], [notice])
    expect(result[0].status).toBe(1)
    expect(result[0].body).toBe('')
  })
  it('replaces an edited message when its version advances', () => {
    const result = mergeMessages([message('7', '2', 'old')], [message('7', '3', 'edited')])
    expect(preview(result[0])).toBe('edited')
  })
})

import { displayMessages, reconcileHistory, recallLabel } from '../src/models/chat'
const original = {
  ...message('7', '2', 'original content'),
  sender_uid: '42',
  sender_name: '小林',
  srv_ts: 1700000000000,
}
const following = { ...message('9', '4', 'following content'), srv_ts: 1700000001000 }
const recall = {
  ...message('20', '10'),
  msg_type: 11,
  ref_seq: '7',
  body: JSON.stringify({ operation: 2, ref_seq: '7', operator_uid: '42' }),
  srv_ts: 1700000300000,
} as Message

describe('WeChat-style message replacement', () => {
  it('keeps one centered recall placeholder at the original SEQ and preserves its metadata', () => {
    const rows = displayMessages(mergeMessages([original, following], [recall]))
    expect(rows.map((row) => row.msg_seq)).toEqual(['7', '9'])
    expect(rows[0]).toMatchObject({
      status: 1,
      body: '',
      srv_ts: original.srv_ts,
      sender_name: '小林',
    })
    expect(recallLabel(rows[0], '42')).toBe('你撤回了一条消息')
    expect(recallLabel(rows[0], '43')).toBe('对方撤回了一条消息')
    expect(recallLabel(rows[0], '43', true)).toBe('“小林”撤回了一条消息')
  })
  it('restores the original position on reopening when history only contains the recall notice', () => {
    const rows = displayMessages(mergeMessages([], [following, recall]))
    expect(rows.map((row) => row.msg_seq)).toEqual(['7', '9'])
    expect(rows[0].status).toBe(1)
    expect(rows.some((row) => row.msg_seq === '20')).toBe(false)
  })
  it('keeps the placeholder and original timestamp after an authoritative history refresh', () => {
    const current = mergeMessages([original, following], [recall])
    const refreshed = reconcileHistory(current, [following, recall], '0', '20')
    const rows = displayMessages(refreshed)
    expect(rows.map((row) => row.msg_seq)).toEqual(['7', '9'])
    expect(rows[0].srv_ts).toBe(original.srv_ts)
    expect(rows[0].body).toBe('')
  })
  it('keeps recalled metadata across scan ranges and removes an orphaned placeholder', () => {
    const current = mergeMessages([original, following], [recall])
    const firstRange = reconcileHistory(current, [following], '0', '9')
    expect(displayMessages(firstRange)[0]).toMatchObject({ status: 1, srv_ts: original.srv_ts })
    const secondRange = reconcileHistory(firstRange, [], '9', '20')
    expect(displayMessages(secondRange).map((message) => message.msg_seq)).toEqual(['9'])
  })
  it('replaces edited content in place with stable ordering and original timestamp', () => {
    const edited = {
      ...original,
      body: JSON.stringify({ content: 'edited content' }),
      change_seq: '12',
    }
    const rows = displayMessages(mergeMessages([original, following], [edited]))
    expect(rows.map((row) => row.msg_seq)).toEqual(['7', '9'])
    expect(preview(rows[0])).toBe('edited content')
    expect(rows[0].srv_ts).toBe(original.srv_ts)
  })
  it('does not duplicate a recall or restore content after duplicate and stale deliveries', () => {
    const current = mergeMessages([original, following], [recall])
    const rows = displayMessages(mergeMessages(current, [recall, original, recall]))
    expect(rows).toHaveLength(2)
    expect(rows[0].body).toBe('')
    expect(rows[0].status).toBe(1)
  })
})
