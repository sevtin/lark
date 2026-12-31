package constant

const (
	// SocialRequestPending 表示好友或入群申请等待审批。
	SocialRequestPending uint32 = 0
	// SocialRequestAccepted 表示好友或入群申请已同意。
	SocialRequestAccepted uint32 = 1
	// SocialRequestRejected 表示好友或入群申请已拒绝。
	SocialRequestRejected uint32 = 2
	// SocialRequestExpired 表示好友或入群申请已过期。
	SocialRequestExpired uint32 = 4
)

const (
	// FriendPolicyAllow 表示允许直接添加好友。
	FriendPolicyAllow uint32 = 0
	// FriendPolicyApproval 表示好友申请需要对方验证。
	FriendPolicyApproval uint32 = 1
	// FriendPolicyDeny 表示禁止添加好友。
	FriendPolicyDeny uint32 = 2
)

const (
	// GroupJoinPolicyOpen 表示允许直接加入群。
	GroupJoinPolicyOpen uint32 = 0
	// GroupJoinPolicyApproval 表示入群申请需要审批。
	GroupJoinPolicyApproval uint32 = 1
	// GroupJoinPolicyInviteOnly 表示群仅允许受邀加入。
	GroupJoinPolicyInviteOnly uint32 = 2
)

const (
	// GroupInvitePolicyManagers 表示群主和具有邀请权限的管理员可以邀请。
	GroupInvitePolicyManagers uint32 = 0
	// GroupInvitePolicyAllMembers 表示普通成员也可以邀请，仍须检查禁邀权限。
	GroupInvitePolicyAllMembers uint32 = 1
)

const (
	// GroupMentionAllManagers 表示只有群主和管理员可以提醒全群。
	GroupMentionAllManagers uint32 = 0
	// GroupMentionAllMembers 表示所有有效群成员可以提醒全群。
	GroupMentionAllMembers uint32 = 1
)
