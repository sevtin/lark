package po

// RedEnvelopeReceiver 对应red_envelope_receiver表；资金记录不软删除。
type RedEnvelopeReceiver struct {
	// 红包ID
	EnvelopeID uint64 `json:"envelope_id,string" gorm:"column:envelope_id;type:bigint unsigned;primaryKey;not null;default:0"`
	// 允许领取的UID，仅私聊对方及群内指定成员写入
	ReceiverUID uint64 `json:"receiver_uid,string" gorm:"column:receiver_uid;type:bigint unsigned;primaryKey;not null;default:0"`
	// 名单创建时间，毫秒，支付前确定且随后不可修改
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
}

func (RedEnvelopeReceiver) TableName() string { return "red_envelope_receiver" }
