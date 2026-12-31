package po

type MessageUserRule struct {
	// 会话ID
	ConvId uint64 `json:"conv_id" gorm:"column:conv_id;type:bigint unsigned;primaryKey;not null;index:idx_user_messages,priority:2"`
	// 消息SEQ
	MsgSeq uint64 `json:"msg_seq" gorm:"column:msg_seq;type:bigint unsigned;primaryKey;not null;index:idx_user_messages,priority:3"`
	// 指定用户UID；规则本身不授予会话访问权
	Uid uint64 `json:"uid" gorm:"column:uid;type:bigint unsigned;primaryKey;not null;index:idx_user_messages,priority:1"`
	// 0:非指定计数成员 1:指定计数成员；仅在SELECTED_VISIBLE且消息可见时生效
	IsUnreadTarget uint32 `json:"is_unread_target" gorm:"column:is_unread_target;type:tinyint unsigned;not null;default:0;index:idx_user_messages,priority:4"`
}

func (MessageUserRule) TableName() string { return "message_user_rule" }
