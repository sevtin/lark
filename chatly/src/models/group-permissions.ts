export enum GroupMemberStatus {
  Active = 0,
  Left = 1,
  Removed = 2,
  Banned = 3,
}

export enum GroupRole {
  Member = 0,
  Admin = 1,
  Owner = 2,
}
export enum GroupJoinPolicy {
  Open = 0,
  Approval = 1,
  InviteOnly = 2,
}

import type { dto_group } from '../api/contracts'

type Member = Pick<
  dto_group.ConversationMember,
  'member_uid' | 'member_status' | 'role' | 'admin_rights' | 'banned_rights' | 'banned_until_ts'
>

export const GroupRight = {
  invite: 4,
  edit: 8,
  moderate: 32,
} as const

export function isGroupOwner(member: Member | null): boolean {
  return member?.member_status === 0 && member.role === 2
}

export function canManageGroup(member: Member | null, right: number): boolean {
  return (
    isGroupOwner(member) ||
    (member?.member_status === 0 &&
      member.role === 1 &&
      (BigInt(member.admin_rights || 0) & BigInt(right)) !== 0n)
  )
}

function activeBans(member: Member, now: number): bigint {
  const until = Number(member.banned_until_ts)
  return !until || until > now ? BigInt(member.banned_rights || 0) : 0n
}

export function canInviteToGroup(
  member: Member | null,
  group: dto_group.Conversation | null,
  config: dto_group.GroupConfig | null,
  now = Date.now(),
): boolean {
  if (canManageGroup(member, GroupRight.invite)) return true
  if (member?.member_status !== 0 || member.role !== 0 || config?.invite_policy !== 1) return false
  return ((BigInt(group?.permissions || 0) | activeBans(member, now)) & 4n) === 0n
}

export function canModerateGroupMember(actor: Member | null, target: Member): boolean {
  return (
    canManageGroup(actor, GroupRight.moderate) &&
    target.member_status === 0 &&
    target.member_uid !== actor?.member_uid &&
    target.role < (actor?.role ?? 0)
  )
}

export function isGroupMemberMuted(member: Member, now = Date.now()): boolean {
  return member.role !== 2 && (activeBans(member, now) & 3n) !== 0n
}
