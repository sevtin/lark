package po

type ConversationSyncClock struct {
	// 单例索引时钟，固定1
	ID uint32 `json:"id" gorm:"column:id;type:tinyint unsigned;primaryKey;not null"`
	// 索引代次，重建时必须更换
	StateID string `json:"state_id" gorm:"column:state_id;type:char(36);not null"`
	// 已提交索引批次水位
	Revision uint64 `json:"revision" gorm:"column:revision;type:bigint unsigned;not null;default:0"`
}

func (ConversationSyncClock) TableName() string { return "conversation_sync_clock" }
