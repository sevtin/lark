package constant

const (
	// ConversationTypePrivate 表示私聊，包括发给自己的收藏消息。
	ConversationTypePrivate uint32 = 1
	// ConversationTypeGroup 表示群聊。
	ConversationTypeGroup uint32 = 2
	// ConversationTypeChannel 表示广播频道。
	ConversationTypeChannel uint32 = 3
)

const (
	// ConversationStatusActive 表示会话正常开放。
	ConversationStatusActive uint32 = 0
	// ConversationStatusClosed 表示会话已关闭，禁止发送消息。
	ConversationStatusClosed uint32 = 1
)

const (
	// ConversationRoleMember 表示普通成员。
	ConversationRoleMember uint32 = iota
	// ConversationRoleAdmin 表示管理员。
	ConversationRoleAdmin
	// ConversationRoleOwner 表示群主。
	ConversationRoleOwner
)

const (
	// ConversationMemberActive 表示成员当前有效。
	ConversationMemberActive uint32 = iota
	// ConversationMemberLeft 表示成员已主动退出。
	ConversationMemberLeft
	// ConversationMemberRemoved 表示成员已被移除。
	ConversationMemberRemoved
	// ConversationMemberBanned 表示成员已被封禁。
	ConversationMemberBanned
)

// Restrictions are stored in conversation.permissions and conversation_member.banned_rights.
const (
	// ConversationRestrictText 表示限制发送文字类消息。
	ConversationRestrictText uint64 = 1 << 0
	// ConversationRestrictMedia 表示限制发送媒体类消息。
	ConversationRestrictMedia uint64 = 1 << 1
	// ConversationRestrictInvite 表示限制邀请成员。
	ConversationRestrictInvite uint64 = 1 << 2
	// ConversationRestrictPin 表示限制置顶消息。
	ConversationRestrictPin uint64 = 1 << 4
	// ConversationRestrictMessages 同时限制发送文字和媒体类消息。
	ConversationRestrictMessages = ConversationRestrictText | ConversationRestrictMedia
)

// Administrator grants are stored in conversation_member.admin_rights.
const (
	// ConversationAdminInvite 允许管理员邀请成员和审批入群。
	ConversationAdminInvite uint64 = 1 << 2
	// ConversationAdminEditInfo 允许管理员编辑群资料。
	ConversationAdminEditInfo uint64 = 1 << 3
	// ConversationAdminPin 允许管理员置顶消息。
	ConversationAdminPin uint64 = 1 << 4
	// ConversationAdminManageMembers 允许管理员管理成员，具体操作仍受角色层级约束。
	ConversationAdminManageMembers uint64 = 1 << 5
)
