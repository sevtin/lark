// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { chat } from '../src/stores/chat'
import { api } from '../src/api/client'
import { useMessageSenders } from '../src/composables/useMessageSenders'
import type { dto_friend } from '../src/api/contracts'
import type { Profile } from '../src/models/chat'
const message = {
  conv_type: 1,
  sender_uid: '9007199254740993',
  sender_name: '发送时昵称',
  sender_avatar: 'https://example.com/snapshot.jpg',
}
const profile = {
  uid: message.sender_uid,
  nickname: '当前昵称',
  avatar_small: 'https://example.com/current.jpg',
} as Profile
const friend = (remark: string, deleted_ts = 0): dto_friend.Friend => ({
  blocked: false,
  nickname: '',
  avatar_small: '',
  relation_id: '1',
  uid: '42',
  friend_uid: message.sender_uid,
  conv_id: '99',
  remark,
  deleted_ts,
  source: 1,
  ver: '1',
  created_ts: 0,
  updated_ts: 0,
})
afterEach(() => {
  chat.reset()
  vi.restoreAllMocks()
})
describe('local sender identity lookup', () => {
  it('prefers the group snapshot over a private remark and profile nickname', () => {
    chat.friends = [friend('私聊备注')]
    chat.profiles[message.sender_uid] = profile
    const { sender } = useMessageSenders()
    expect(sender({ ...message, conv_type: 2, sender_name: '群昵称' }).name).toBe('群昵称')
    expect(sender({ ...message, conv_type: 2, sender_name: '' }).name).toBe('当前昵称')
  })

  it('uses the local friend remark and current avatar without requesting friend detail', () => {
    const request = vi.spyOn(api, 'call')
    chat.profiles[message.sender_uid] = profile
    chat.friends = [friend('我的备注')]
    const { sender } = useMessageSenders()
    expect(sender(message)).toEqual({ name: '我的备注', avatar: profile.avatar_small })
    expect(request).not.toHaveBeenCalled()
  })
  it('reacts to remark edits, clearing and friend removal while preserving snapshots', () => {
    chat.profiles[message.sender_uid] = profile
    chat.friends = [friend('原备注')]
    const { sender } = useMessageSenders()
    expect(sender(message).name).toBe('原备注')
    chat.friends[0]!.remark = '新备注'
    expect(sender(message).name).toBe('新备注')
    chat.friends[0]!.remark = ''
    expect(sender(message).name).toBe('当前昵称')
    chat.friends = [friend('已删除好友的备注', 1)]
    expect(sender(message).name).toBe('当前昵称')
    chat.profiles = {}
    expect(sender(message)).toEqual({ name: '发送时昵称', avatar: message.sender_avatar })
    expect(message.sender_name).toBe('发送时昵称')
  })
  it('uses the latest own profile and falls back across avatar sizes', () => {
    chat.profile = {
      ...profile,
      avatar_small: '',
      avatar_medium: 'https://example.com/medium.jpg',
    } as import('../src/api/contracts').dto_user.UserProfile
    const { sender } = useMessageSenders()
    expect(sender(message)).toEqual({ name: '当前昵称', avatar: 'https://example.com/medium.jpg' })
    chat.profile.nickname = '新昵称'
    expect(sender(message).name).toBe('新昵称')
  })
  it('coalesces profile requests for repeated senders and limits concurrency to four', async () => {
    let active = 0,
      peak = 0
    chat.friends = Array.from({ length: 10 }, (_, index) => ({
      friend_uid: String(index + 1),
    })) as never
    const request = vi.spyOn(api, 'call').mockImplementation(async (_endpoint, params) => {
      active++
      peak = Math.max(peak, active)
      await new Promise((resolve) => setTimeout(resolve, 1))
      active--
      return {
        profile: { uid: (params as { target_uid: string }).target_uid, nickname: '好友' },
      } as never
    })
    await Promise.all([
      chat.loadProfiles(['1', '2', '3', '4', '5', '6', '7', '8']),
      chat.loadProfiles(['1', '2', '9', '10']),
    ])
    expect(request).toHaveBeenCalledTimes(10)
    expect(peak).toBeLessThanOrEqual(4)
    expect(Object.keys(chat.profiles)).toHaveLength(10)
  })
})
