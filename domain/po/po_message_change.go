package po

// MessageChange 仅记录需要恢复的位置；正文由实时读取入口鉴权后查询。
type MessageChange struct {
	// 是否首次创建该物理位置；隐藏的新消息不会使旧缓存失效。
	Created bool `json:"created" gorm:"column:created;type:tinyint unsigned;not null;default:0"`
	// 会话ID。
	ConvId uint64 `json:"conv_id" gorm:"column:conv_id;type:bigint unsigned;primaryKey;not null"`
	// 受众UID；0为共享变化，其他值仅本人消费。
	OwnerUid uint64 `json:"owner_uid" gorm:"column:owner_uid;type:bigint unsigned;primaryKey;not null"`
	// 已提交会话事件SEQ；允许空洞。
	EventSeq uint64 `json:"event_seq" gorm:"column:event_seq;type:bigint unsigned;primaryKey;not null"`
	// 变化目标消息SEQ，个人删除不改变共享消息版本。
	MsgSeq uint64 `json:"msg_seq" gorm:"column:msg_seq;type:bigint unsigned;primaryKey;not null"`
}

func (MessageChange) TableName() string { return "message_change" }
