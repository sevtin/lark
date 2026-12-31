// @vitest-environment happy-dom
import { describe, it, expect, vi } from 'vitest'
import { relationTipText } from '../src/models/relation-tip'
import { preview, type Message } from '../src/models/chat'
import { chat } from '../src/stores/chat'

function tip(operation: number, members = [{ uid: '20', display_name: '李四' }]): Message {
  return {
    conv_id: '9',
    conv_type: operation === 9 ? 1 : 2,
    msg_seq: '7',
    srv_msg_id: '100',
    sender_uid: '0',
    source: 2,
    msg_type: 11,
    unread_mode: 0,
    status: 0,
    change_seq: '8',
    body: JSON.stringify({
      operation,
      relation_tip: {
        actor: { uid: '10', display_name: '张三' },
        members: operation === 11 ? [] : members,
      },
    }),
  } as Message
}
describe('persistent Chinese relation tips', () => {
  it('renders snapshots, viewer identity and abbreviated member lists in Chinese', () => {
    expect(relationTipText(tip(9), '10')).toBe('你们已成为好友，可以开始聊天了')
    expect(relationTipText(tip(10), '10')).toBe('你邀请李四加入群聊')
    expect(relationTipText(tip(10), '20')).toBe('张三邀请你加入群聊')
    expect(relationTipText(tip(11), '10')).toBe('你加入群聊')
    expect(relationTipText(tip(11), '20')).toBe('张三加入群聊')
    const many = tip(
      10,
      ['20', '21', '22', '23'].map((uid) => ({ uid, display_name: uid })),
    )
    expect(relationTipText(many, '10')).toBe('你邀请20、21、22等 4 人加入群聊')
  })
  it('keeps previews in Chinese regardless of browser language or old preferences', () => {
    vi.spyOn(navigator, 'language', 'get').mockReturnValue('en-US')
    localStorage.setItem('chatly:relation-locale', 'en')
    expect(preview(tip(9))).toContain('成为好友')
    localStorage.clear()
    vi.restoreAllMocks()
  })
  it('treats real-time tips as sync signals and suppresses duplicate delivery without reporting read', () => {
    chat.reset()
    chat.selected = { conversation: { conv_id: '9' }, settings: {} } as any
    const refresh = vi.spyOn(chat as any, 'refreshAfterPush').mockImplementation(() => {})
    const read = vi.spyOn(chat, 'markRead').mockResolvedValue(undefined)
    chat.receive(tip(10))
    chat.receive(tip(10))
    expect(chat.messages).toEqual([])
    expect(read).not.toHaveBeenCalled()
    expect(refresh).toHaveBeenCalledTimes(1)
    vi.restoreAllMocks()
    chat.reset()
  })
})
