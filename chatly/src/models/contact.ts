import type { dto_friend, dto_group } from '../api/contracts'
import type { Profile } from './chat'

/** 本人备注优先；详情查询的实时资料覆盖同步时的公开资料快照。 */
export function contactName(friend: dto_friend.Friend, profile?: Profile) {
  return friend.remark || profile?.nickname || friend.nickname || friend.friend_uid
}
export function contactAvatar(friend: dto_friend.Friend, profile?: Profile) {
  return profile?.avatar_small || friend.avatar_small
}

export type ContactCardCategory = 'friend' | 'group'

/** Keep the card picker limited to the selected section of the current contact list. */
export function contactCardOptions(
  category: ContactCardCategory,
  friends: dto_friend.Friend[],
  groups: dto_group.Conversation[],
  profiles: Record<string, Profile>,
) {
  if (category === 'friend')
    return friends.map((friend) => ({
      label: contactName(friend, profiles[friend.friend_uid]),
      value: `friend:${friend.friend_uid}`,
    }))
  return groups
    .filter((group) => group.conv_type === 2)
    .map((group) => ({ label: group.conv_name, value: `group:${group.conv_id}` }))
}

// 消息名片类型，与当前服务端ContactCardMsg协议一致。
export enum ContactCardType {
  Person = 1,
  Group = 2,
}
export interface CardConversation {
  id: string
  type: number
  title: string
  avatar?: string
}

/** 消息名片的公开展示快照，不作为当前关系或权限凭证。 */
export interface ContactCardSnapshot {
  display_name?: string
  description?: string
  avatar_small?: string
}
