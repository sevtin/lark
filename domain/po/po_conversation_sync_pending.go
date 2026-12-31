package po

import "time"

type ConversationSyncPending struct {
	// 0为共享变化，正数为本人变化
	Uid uint64 `json:"uid" gorm:"column:uid;type:bigint unsigned;primaryKey;not null;index:idx_pending_age,priority:2"`
	// 待处理会话ID，同一所有者的变化合并
	ConvId uint64 `json:"conv_id" gorm:"column:conv_id;type:bigint unsigned;primaryKey;not null;index:idx_pending_age,priority:3"`
	// 本轮首次登记时间，由数据库生成；重复登记不刷新，投影完成后再次入队重新计时。
	EnqueuedAt time.Time `json:"enqueued_at" gorm:"column:enqueued_at;type:timestamp(3);not null;default:CURRENT_TIMESTAMP(3);->;index:idx_pending_age,priority:1"`
}

func (ConversationSyncPending) TableName() string { return "conversation_sync_pending" }
