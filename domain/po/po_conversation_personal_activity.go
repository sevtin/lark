package po

type ConversationPersonalActivity struct {
	// 投影所属用户
	Uid uint64 `json:"uid" gorm:"column:uid;type:bigint unsigned;primaryKey;index:idx_activity_time,priority:1;not null"`
	// 会话ID
	ConvId uint64 `json:"conv_id" gorm:"column:conv_id;type:bigint unsigned;primaryKey;index:idx_activity_time,priority:3;not null"`
	// message 数据代次
	SourceEpoch string `json:"source_epoch" gorm:"column:source_epoch;type:varchar(64);not null"`
	// 快照读取时的会话事件水位
	SourceEventSeq uint64 `json:"source_event_seq" gorm:"column:source_event_seq;type:bigint unsigned;not null;default:0"`
	// 快照读取时的个人状态版本，个人删除不推进会话事件水位
	SourceStateVer uint64 `json:"source_state_ver" gorm:"column:source_state_ver;type:bigint unsigned;not null;default:0"`
	// 本人是否有个人删除记录
	HasDeletes bool `json:"has_deletes" gorm:"column:has_deletes;type:tinyint unsigned;not null;default:0"`
	// 指定可见预览消息SEQ
	PreviewMsgSeq uint64 `json:"preview_msg_seq" gorm:"column:preview_msg_seq;type:bigint unsigned;not null;default:0"`
	// 指定可见预览原始位置
	PreviewVisibleFromSeq uint64 `json:"preview_visible_from_seq" gorm:"column:preview_visible_from_seq;type:bigint unsigned;not null;default:0"`
	// 指定可见预览时间，Unix毫秒
	PreviewSrvTs uint64 `json:"preview_srv_ts" gorm:"column:preview_srv_ts;type:bigint unsigned;index:idx_activity_time,priority:2;not null;default:0"`
	// 最近从message读取权威源的时间，Unix毫秒
	RefreshedTs uint64 `json:"refreshed_ts" gorm:"column:refreshed_ts;type:bigint unsigned;not null;default:0"`
}

func (ConversationPersonalActivity) TableName() string { return "conversation_personal_activity" }
