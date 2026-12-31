import type { dto_group } from '../api/contracts'

/** A selected group member and the display name captured by the picker. */
export interface GroupMemberSelection {
  uid: string
  name: string
}

/** Group aliases take precedence over public nicknames; IDs remain the final fallback. */
export function groupMemberName(
  member: Pick<dto_group.ConversationMember, 'alias' | 'nickname' | 'member_uid'>,
): string {
  return member.alias || member.nickname || member.member_uid
}
