import type { Message, Profile } from './chat'

/** Resolve presentation without modifying the message's original sender snapshot. */
export function messageSender(
  message: Pick<Message, 'sender_uid' | 'sender_name' | 'sender_avatar'>,
  profile?: Pick<Profile, 'nickname' | 'avatar_small' | 'avatar_medium' | 'avatar_large'> | null,
  remark = '',
) {
  return {
    name: remark || profile?.nickname || message.sender_name || message.sender_uid || '用户',
    avatar:
      profile?.avatar_small ||
      profile?.avatar_medium ||
      profile?.avatar_large ||
      message.sender_avatar,
  }
}
