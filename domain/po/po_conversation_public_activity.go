package po

type ConversationPublicActivity struct {
	// 会话ID
	ConvId uint64 `json:"conv_id" gorm:"column:conv_id;type:bigint unsigned;primaryKey;index:idx_activity_time,priority:2;not null"`
	// message 数据代次
	SourceEpoch string `json:"source_epoch" gorm:"column:source_epoch;type:varchar(64);not null"`
	// 已投影的消息提交水位
	MsgSeq uint64 `json:"msg_seq" gorm:"column:msg_seq;type:bigint unsigned;not null;default:0"`
	// 已投影的消息事件水位
	EventSeq uint64 `json:"event_seq" gorm:"column:event_seq;type:bigint unsigned;not null;default:0"`
	// 公共预览消息SEQ
	PreviewMsgSeq uint64 `json:"preview_msg_seq" gorm:"column:preview_msg_seq;type:bigint unsigned;not null;default:0"`
	// 公共预览原始可见位置
	PreviewVisibleFromSeq uint64 `json:"preview_visible_from_seq" gorm:"column:preview_visible_from_seq;type:bigint unsigned;not null;default:0"`
	// 公共预览服务端时间，Unix毫秒
	PreviewSrvTs uint64 `json:"preview_srv_ts" gorm:"column:preview_srv_ts;type:bigint unsigned;index:idx_activity_time,priority:1;not null;default:0"`
	// 最近从message读取权威源的时间，Unix毫秒
	RefreshedTs uint64 `json:"refreshed_ts" gorm:"column:refreshed_ts;type:bigint unsigned;not null;default:0"`
}

func (ConversationPublicActivity) TableName() string { return "conversation_public_activity" }
