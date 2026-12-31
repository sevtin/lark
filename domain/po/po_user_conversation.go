package po

type UserConversation struct {
	// 所属用户UID
	Uid uint64 `json:"uid,string" gorm:"column:uid;type:bigint unsigned;primaryKey;not null;index:idx_user_conversations,priority:1;index:idx_user_group_ver,priority:1;index:idx_user_group_full,priority:1;index:idx_user_list_versions,priority:1"`
	// 会话ID
	ConvId uint64 `json:"conv_id,string" gorm:"column:conv_id;type:bigint unsigned;primaryKey;not null;index:idx_user_conversations,priority:3;index:idx_user_group_ver,priority:4;index:idx_user_group_full,priority:4;index:idx_user_list_versions,priority:4"`
	// 会话类型投影，与conversation一致；0:待回填 1:私聊 2:群聊 3:频道
	ConvType uint32 `json:"conv_type" gorm:"column:conv_type;type:tinyint unsigned;not null;default:0;index:idx_user_group_ver,priority:2;index:idx_user_group_full,priority:2"`
	// 本行最近群列表变更对应user_list_state(uid,2).ver；独立于state_ver；0:存量基线或已清理墓碑
	GroupVer uint64 `json:"group_ver" gorm:"column:group_ver;type:bigint unsigned;not null;default:0;index:idx_user_group_ver,priority:3"`
	// 个人列表移除时间，毫秒；0:在列表中；删除好友、本人拉黑、退群或群关闭等置正数，与deleted_ts独立
	RemovedTs uint64 `json:"removed_ts" gorm:"column:removed_ts;type:bigint unsigned;not null;default:0;index:idx_user_group_full,priority:3;index:idx_user_list_versions,priority:3"`
	// 私聊为friend.remark的冗余投影，好友备注变更同事务同步；群/频道为本人独立备注；空表示未设置
	Remark string `json:"remark" gorm:"column:remark;type:varchar(64);not null;default:"`
	// 成员状态，与conversation_member同步；0:有效 1:主动退出 2:被移除 3:封禁加入
	MemberStatus uint32 `json:"member_status" gorm:"column:member_status;type:tinyint unsigned;not null;default:0;index:idx_user_conversations,priority:2;index:idx_user_list_versions,priority:2"`
	// 成员角色，与conversation_member同步；0:普通成员 1:管理员 2:群主/频道主
	Role uint32 `json:"role" gorm:"column:role;type:tinyint unsigned;not null;default:0;index:idx_user_conversations,priority:6"`
	// 可见历史最小SEQ，与conversation_member同步；列表仍实时核对成员边界
	MinVisibleSeq uint64 `json:"min_visible_seq" gorm:"column:min_visible_seq;type:bigint unsigned;not null;default:0;index:idx_user_conversations,priority:4"`
	// 本人清空历史截止SEQ，与conversation_member同步
	ClearSeq uint64 `json:"clear_seq" gorm:"column:clear_seq;type:bigint unsigned;not null;default:0;index:idx_user_conversations,priority:5"`
	// 个人会话行版本，Repository更新本行时同语句递增；已读及个人删除版本另存消息库
	StateVer uint64 `json:"state_ver" gorm:"column:state_ver;type:bigint unsigned;not null;default:0;index:idx_user_list_versions,priority:5"`
	// 手动标为未读；独立于已读游标和未读数
	UnreadMark uint32 `json:"unread_mark" gorm:"column:unread_mark;type:tinyint unsigned;not null;default:0"`
	// 免打扰截止时间，毫秒；0:关闭 18446744073709551615:永久
	MuteUntilTs uint64 `json:"mute_until_ts" gorm:"column:mute_until_ts;type:bigint unsigned;not null;default:0"`
	// 0:主列表 1:归档；自定义筛选文件夹另建多对多关系
	FolderId uint32 `json:"folder_id" gorm:"column:folder_id;type:tinyint unsigned;not null;default:0"`
	// 当前文件夹内置顶顺序；0:未置顶；正数越小越靠前
	PinnedOrder uint32 `json:"pinned_order" gorm:"column:pinned_order;type:int unsigned;not null;default:0"`
	// 移除个人会话时的共享SEQ水位；之后有可见新消息则读取时重新显示
	HiddenSeq uint64 `json:"hidden_seq" gorm:"column:hidden_seq;type:bigint unsigned;not null;default:0"`
	// 首次创建个人会话时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
	// 个人会话状态更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
	// 仅从本人会话列表移除的时间，毫秒；0:显示
	DeletedTs uint64 `json:"deleted_ts" gorm:"column:deleted_ts;type:bigint unsigned;not null;default:0"`
}

func (UserConversation) TableName() string { return "user_conversation" }
