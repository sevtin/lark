package po

type MessagePin struct {
	// 消息置顶ID，雪花ID
	PinId uint64 `json:"pin_id" gorm:"column:pin_id;type:bigint unsigned;primaryKey;not null;index:idx_conv_pins,priority:3"`
	// 所属会话ID
	ConvId uint64 `json:"conv_id" gorm:"column:conv_id;type:bigint unsigned;not null;uniqueIndex:uniq_conv_message,priority:1;index:idx_conv_pins,priority:1"`
	// 消息SEQ，与conv_id共同定位本库message
	MsgSeq uint64 `json:"msg_seq" gorm:"column:msg_seq;type:bigint unsigned;not null;uniqueIndex:uniq_conv_message,priority:2"`
	// 最近置顶/取消置顶的操作人UID
	OperatorUid uint64 `json:"operator_uid" gorm:"column:operator_uid;type:bigint unsigned;not null"`
	// 最近置顶时间，毫秒
	PinnedTs uint64 `json:"pinned_ts" gorm:"column:pinned_ts;type:bigint unsigned;not null;default:0"`
	// 首次创建时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
	// 更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
	// 取消置顶时间，毫秒；0:置顶中
	DeletedTs uint64 `json:"deleted_ts" gorm:"column:deleted_ts;type:bigint unsigned;not null;default:0;index:idx_conv_pins,priority:2"`
}

func (MessagePin) TableName() string { return "message_pin" }
