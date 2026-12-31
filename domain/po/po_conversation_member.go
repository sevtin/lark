package po

type ConversationMember struct {
	// 最近加入时的成员版本，普通资料及发送限制变更不修改。
	JoinVer uint64 `json:"join_ver" gorm:"column:join_ver;type:bigint unsigned;not null;default:0"`
	// 会话ID
	ConvId uint64 `json:"conv_id" gorm:"column:conv_id;type:bigint unsigned;primaryKey;not null;index:idx_conv_members,priority:1;index:idx_conv_role,priority:1;index:idx_conv_member_ver,priority:1;index:idx_member_approval,priority:4"`
	// 成员UID
	MemberUid uint64 `json:"member_uid" gorm:"column:member_uid;type:bigint unsigned;primaryKey;not null;index:idx_conv_members,priority:3;index:idx_conv_role,priority:4;index:idx_conv_member_ver,priority:3;index:idx_member_approval,priority:1"`
	// 成员在群内的昵称
	Alias string `json:"alias" gorm:"column:alias;type:varchar(64);not null;default:"`
	// 0:普通成员 1:管理员 2:群主/频道主
	Role uint32 `json:"role" gorm:"column:role;type:tinyint unsigned;not null;default:0;index:idx_conv_role,priority:3;index:idx_member_approval,priority:3"`
	// 0:有效 1:主动退出 2:被移除 3:封禁加入
	MemberStatus uint32 `json:"member_status" gorm:"column:member_status;type:tinyint unsigned;not null;default:0;index:idx_conv_members,priority:2;index:idx_conv_role,priority:2;index:idx_conv_member_ver,priority:4;index:idx_member_approval,priority:2"`
	// 管理员允许权限位图，仅管理员角色使用
	AdminRights uint64 `json:"admin_rights" gorm:"column:admin_rights;type:bigint unsigned;not null;default:0"`
	// 普通成员额外禁止权限位图，与免打扰无关
	BannedRights uint64 `json:"banned_rights" gorm:"column:banned_rights;type:bigint unsigned;not null;default:0"`
	// 额外禁止权限到期时间，毫秒；0:永久；仅作用于banned_rights
	BannedUntilTs uint64 `json:"banned_until_ts" gorm:"column:banned_until_ts;type:bigint unsigned;not null;default:0"`
	// 0:创建 1:邀请 2:邀请链接 3:公开加入 4:申请批准
	JoinSource uint32 `json:"join_source" gorm:"column:join_source;type:tinyint unsigned;not null;default:0"`
	// 邀请人UID；0:无
	InviterUid uint64 `json:"inviter_uid" gorm:"column:inviter_uid;type:bigint unsigned;not null;default:0"`
	// 最近加入时间，毫秒
	JoinedTs uint64 `json:"joined_ts" gorm:"column:joined_ts;type:bigint unsigned;not null;default:0"`
	// 最近退出/移除/封禁时间，毫秒；有效成员为0
	LeftTs uint64 `json:"left_ts" gorm:"column:left_ts;type:bigint unsigned;not null;default:0"`
	// 可见历史的最小SEQ，含该序号；0:从最早消息可见
	MinVisibleSeq uint64 `json:"min_visible_seq" gorm:"column:min_visible_seq;type:bigint unsigned;not null;default:0"`
	// 本人清空历史的截止SEQ，含该序号；0:未清空
	ClearSeq uint64 `json:"clear_seq" gorm:"column:clear_seq;type:bigint unsigned;not null;default:0"`
	// 该成员最近变更对应的conversation.member_ver
	MemberVer uint64 `json:"member_ver" gorm:"column:member_ver;type:bigint unsigned;not null;default:0;index:idx_conv_member_ver,priority:2"`
	// 首次建立关系时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
	// 关系更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
}

func (ConversationMember) TableName() string { return "conversation_member" }
