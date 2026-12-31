package po

type Conversation struct {
	// 会话ID，MySQL自增，从100000开始
	ConvId uint64 `json:"conv_id" gorm:"column:conv_id;type:bigint unsigned;primaryKey;autoIncrement;not null;index:idx_creator,priority:3"`
	// 最初创建者UID，转让群主时不变
	CreatorUid uint64 `json:"creator_uid" gorm:"column:creator_uid;type:bigint unsigned;not null;index:idx_creator,priority:1"`
	// 1:私聊（含收藏消息） 2:群聊 3:广播频道
	ConvType uint32 `json:"conv_type" gorm:"column:conv_type;type:tinyint unsigned;not null"`
	// 0:正常 1:关闭（禁止发送）
	ConvStatus uint32 `json:"conv_status" gorm:"column:conv_status;type:tinyint unsigned;not null;default:0"`
	// 私聊双方较小UID；收藏消息时双方相同；其他类型为NULL
	PrivateUidLow *uint64 `json:"private_uid_low" gorm:"column:private_uid_low;type:bigint unsigned;uniqueIndex:uniq_private_pair,priority:1"`
	// 私聊双方较大UID；收藏消息时与private_uid_low相同；其他类型为NULL
	PrivateUidHigh *uint64 `json:"private_uid_high" gorm:"column:private_uid_high;type:bigint unsigned;uniqueIndex:uniq_private_pair,priority:2"`
	// 成员权限位图
	Permissions uint64 `json:"permissions" gorm:"column:permissions;type:bigint unsigned;not null;default:0"`
	// 群/频道共享头像；私聊展示头像取对方资料
	Avatar string `json:"avatar" gorm:"column:avatar;type:varchar(160);not null;default:"`
	// 群/频道标题；私聊展示名取对方资料或联系人备注
	ConvName string `json:"conv_name" gorm:"column:conv_name;type:varchar(128);not null;default:"`
	// 群/频道简介
	About string `json:"about" gorm:"column:about;type:varchar(255);not null;default:"`
	// 全群清空历史的截止SEQ，含该序号；0:未清空；仅递增，可见范围还受成员min_visible_seq及个人clear_seq限制
	ClearSeq uint64 `json:"clear_seq" gorm:"column:clear_seq;type:bigint unsigned;not null;default:0"`
	// 会话有效成员数缓存，统计member_status=0的成员，由成员变更事务维护；普通私聊2人，收藏消息1人
	MemberCount uint32 `json:"member_count" gorm:"column:member_count;type:int unsigned;not null;default:0"`
	// 群会话成员加入/移除/退出时ver自增
	MemberVer uint64 `json:"member_ver" gorm:"column:member_ver;type:bigint unsigned;not null;default:0"`
	// 共享资料版本；本表更新同语句递增，不因普通消息写入而更新
	SyncVer uint64 `json:"sync_ver" gorm:"column:sync_ver;type:bigint unsigned;not null;default:1"`
	// 创建时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
	// 共享会话资料或状态更新时间，Unix毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
	// 全局删除时间，毫秒；0:未删除
	DeletedTs uint64 `json:"deleted_ts" gorm:"column:deleted_ts;type:bigint unsigned;not null;default:0;index:idx_creator,priority:2"`
}

func (Conversation) TableName() string { return "conversation" }
