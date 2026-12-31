import { expect, it } from 'vitest'
import type { dto_group } from '../src/api/contracts'
import {
  GroupRight,
  canManageGroup,
  canModerateGroupMember,
  canInviteToGroup,
  isGroupMemberMuted,
} from '../src/models/group-permissions'

const member = (changes: Partial<dto_group.ConversationMember> = {}) =>
  ({
    member_uid: '42',
    member_status: 0,
    role: 0,
    admin_rights: 0,
    banned_rights: 0,
    banned_until_ts: 0,
    ...changes,
  }) as dto_group.ConversationMember

it('limits moderation to active lower-role members, excluding the actor', () => {
  const actor = member({ role: 1, admin_rights: GroupRight.moderate })
  expect(canModerateGroupMember(actor, member({ member_uid: '43' }))).toBe(true)
  expect(canModerateGroupMember(actor, member())).toBe(false)
  expect(canModerateGroupMember(actor, member({ member_uid: '43', role: 1 }))).toBe(false)
  expect(canModerateGroupMember(actor, member({ member_uid: '43', member_status: 1 }))).toBe(false)
  expect(canManageGroup(member({ role: 2, member_status: 1 }), GroupRight.edit)).toBe(false)
  expect(canManageGroup(null, GroupRight.edit)).toBe(false)
})

it('expires personal bans exactly at the deadline while retaining group restrictions', () => {
  const user = member({ banned_rights: 7, banned_until_ts: 1000 })
  const group = { permissions: 0 } as dto_group.Conversation
  const config = { invite_policy: 1 } as dto_group.GroupConfig
  expect(canInviteToGroup(user, group, config, 999)).toBe(false)
  expect(isGroupMemberMuted(user, 999)).toBe(true)
  expect(canInviteToGroup(user, group, config, 1000)).toBe(true)
  expect(isGroupMemberMuted(user, 1000)).toBe(false)
  expect(canInviteToGroup(user, { ...group, permissions: 4 }, config, 1000)).toBe(false)
  expect(isGroupMemberMuted(member({ banned_rights: 4 }), 1000)).toBe(false)
  expect(isGroupMemberMuted(member({ role: 2, banned_rights: 3 }), 1000)).toBe(false)
})
