package po

type MessageUserDelete struct {
	// 所属会话ID
	ConvId uint64 `json:"conv_id" gorm:"column:conv_id;type:bigint unsigned;not null;primaryKey;index:idx_deleted_message,priority:1"`
	// 删除操作人UID，仅影响本人
	Uid uint64 `json:"uid" gorm:"column:uid;type:bigint unsigned;not null;primaryKey;index:idx_deleted_message,priority:3"`
	// 被删除的消息SEQ
	MsgSeq uint64 `json:"msg_seq" gorm:"column:msg_seq;type:bigint unsigned;not null;primaryKey;index:idx_deleted_message,priority:2"`
	// 删除操作时间，毫秒；记录存在即对本人隐藏，不提供软删除恢复
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
}

func (MessageUserDelete) TableName() string { return "message_user_delete" }
