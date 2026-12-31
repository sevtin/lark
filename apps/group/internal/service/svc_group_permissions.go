package service

import (
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_group"
)

func canManage(member *dto.ConversationMember, right uint64) bool {
	return member != nil && member.MemberStatus == constant.ConversationMemberActive && hasManagementRight(member.Role, member.AdminRights, right)
}

func hasManagementRight(role uint32, rights uint64, required uint64) bool {
	return role == constant.ConversationRoleOwner || role == constant.ConversationRoleAdmin && rights&required != 0
}

// Only the owner can change administrators or ownership. Administrators cannot moderate peers.
func canModerate(actor *dto.ConversationMember, target *dto.ConversationMember) bool {
	return actor.MemberUid != target.MemberUid && target.MemberStatus == constant.ConversationMemberActive && target.Role < actor.Role && canManage(actor, constant.ConversationAdminManageMembers)
}

func canInviteMembers(actor *dto.ConversationMember, conv *dto.Conversation, cfg *dto.GroupConfig, now uint64) bool {
	if actor == nil || actor.MemberStatus != constant.ConversationMemberActive {
		return false
	}
	if canManage(actor, constant.ConversationAdminInvite) {
		return true
	}
	rights := conv.Permissions
	if actor.BannedUntilTs == 0 || actor.BannedUntilTs > now {
		rights |= actor.BannedRights
	}
	return actor.Role == constant.ConversationRoleMember && cfg.InvitePolicy == constant.GroupInvitePolicyAllMembers && rights&constant.ConversationRestrictInvite == 0
}
