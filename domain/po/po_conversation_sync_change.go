package po

type ConversationSyncChange struct {
	// 0为共享变化，正数为本人变化
	Uid uint64 `json:"uid" gorm:"column:uid;type:bigint unsigned;primaryKey;not null;index:idx_owner_revision,priority:1"`
	// 会话ID，不保存资料或消息正文
	ConvId uint64 `json:"conv_id" gorm:"column:conv_id;type:bigint unsigned;primaryKey;not null;index:idx_owner_revision,priority:3"`
	// 索引批次水位
	Revision uint64 `json:"revision" gorm:"column:revision;type:bigint unsigned;not null;index:idx_owner_revision,priority:2"`
}

func (ConversationSyncChange) TableName() string { return "conversation_sync_change" }
