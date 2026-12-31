package po

type GroupConfig struct {
	// 群配置ID，雪花ID
	ConfigId uint64 `json:"config_id,string" gorm:"column:config_id;type:bigint unsigned;primaryKey;not null"`
	// 群会话ID，关联conversation.conv_id
	ConvId uint64 `json:"conv_id,string" gorm:"column:conv_id;type:bigint unsigned;not null;uniqueIndex:uniq_conv,priority:1"`
	// 入群策略；0:允许直接加入 1:需要审批 2:仅限邀请
	JoinPolicy uint32 `json:"join_policy" gorm:"column:join_policy;type:tinyint unsigned;not null;default:1"`
	// 邀请权限；0:群主和管理员 1:所有成员；仍须检查permissions
	InvitePolicy uint32 `json:"invite_policy" gorm:"column:invite_policy;type:tinyint unsigned;not null;default:0"`
	// @所有人权限；0:仅群主和管理员 1:全部有效成员
	MentionAllPolicy uint32 `json:"mention_all_policy" gorm:"column:mention_all_policy;type:tinyint unsigned;not null;default:0"`
	// 是否允许按群名称/会话ID搜索；0:否 1:是；新建群默认允许
	SearchEnabled uint32 `json:"search_enabled" gorm:"column:search_enabled;type:tinyint unsigned;not null;default:1"`
	// 新成员是否可见入群前历史；0:否 1:是；加入时写入成员min_visible_seq
	HistoryVisible uint32 `json:"history_visible" gorm:"column:history_visible;type:tinyint unsigned;not null;default:0"`
	// 有效成员数上限，默认支持十万人群；创建/加人事务中校验
	MemberLimit uint32 `json:"member_limit" gorm:"column:member_limit;type:int unsigned;not null;default:100000"`
	// 创建时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
	// 更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
	// 删除时间，毫秒；0:未删除
	DeletedTs uint64 `json:"deleted_ts" gorm:"column:deleted_ts;type:bigint unsigned;not null;default:0"`
}

func (GroupConfig) TableName() string { return "group_config" }
