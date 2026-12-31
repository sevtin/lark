package po

type MessageCommitHead struct {
	// 会话ID
	ConvId uint64 `json:"conv_id" gorm:"column:conv_id;type:bigint unsigned;primaryKey;not null"`
	// 会话内消息SEQ
	MsgSeq uint64 `json:"msg_seq" gorm:"column:msg_seq;type:bigint unsigned;not null;default:0"`
	// 会话内事件SEQ
	EventSeq uint64 `json:"event_seq" gorm:"column:event_seq;type:bigint unsigned;not null;default:0"`
	// 有效公共计数消息总量
	TotalMsgCount int64 `json:"total_msg_count" gorm:"column:total_msg_count;type:bigint;not null;default:0"`
	// 公共预览消息SEQ，0表示无摘要
	PreviewMsgSeq uint64 `json:"preview_msg_seq" gorm:"column:preview_msg_seq;type:bigint unsigned;not null;default:0"`
	// 公共预览原始可见位置，撤回时保持不变
	PreviewVisibleFromSeq uint64 `json:"preview_visible_from_seq" gorm:"column:preview_visible_from_seq;type:bigint unsigned;not null;default:0"`
	// 公共预览服务端时间（Unix毫秒）
	PreviewSrvTs uint64 `json:"preview_srv_ts" gorm:"column:preview_srv_ts;type:bigint unsigned;not null;default:0"`
}

func (MessageCommitHead) TableName() string { return "message_commit_head" }
