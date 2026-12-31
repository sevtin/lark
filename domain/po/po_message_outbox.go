package po

type MessageOutbox struct {
	// MQ通知元数据，含会话ID，不含消息正文
	Payload *string `json:"payload" gorm:"column:payload;type:json"`
	// 业务生成的全局事件ID；下游幂等键
	EventId uint64 `json:"event_id" gorm:"column:event_id;type:bigint unsigned;primaryKey;not null;index:idx_dispatch,priority:3;index:idx_acked_cleanup,priority:3"`
	// 1:会话事件 4:个人操作结果及同步通知
	StreamType uint32 `json:"stream_type" gorm:"column:stream_type;type:tinyint unsigned;not null;uniqueIndex:uniq_stream_event,priority:1"`
	// 会话事件使用会话ID，个人事件使用用户UID
	StreamId uint64 `json:"stream_id" gorm:"column:stream_id;type:bigint unsigned;not null;uniqueIndex:uniq_stream_event,priority:2"`
	// 会话事件为流内递增序号；个人通知复用event_id，不表示顺序
	EventSeq uint64 `json:"event_seq" gorm:"column:event_seq;type:bigint unsigned;not null;uniqueIndex:uniq_stream_event,priority:3"`
	// 0:待投递/租约中 1:已投递 2:暂停并告警，禁止静默丢弃
	DeliveryStatus uint32 `json:"delivery_status" gorm:"column:delivery_status;type:tinyint unsigned;not null;default:0;index:idx_dispatch,priority:1;index:idx_acked_cleanup,priority:1"`
	// 下次可抢占时间；持租约时为租约到期时间，毫秒
	AvailableTs uint64 `json:"available_ts" gorm:"column:available_ts;type:bigint unsigned;not null;default:0;index:idx_dispatch,priority:2"`
	// 每次抢占生成的新UUID；完成/重试必须携带此token防旧worker回写
	ClaimToken *string `json:"claim_token" gorm:"column:claim_token;type:binary(16)"`
	// 抢占尝试次数
	Attempts uint32 `json:"attempts" gorm:"column:attempts;type:int unsigned;not null;default:0"`
	// 创建时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null"`
	// Kafka确认时间，毫秒，不表示客户端已读
	AckedTs uint64 `json:"acked_ts" gorm:"column:acked_ts;type:bigint unsigned;not null;default:0;index:idx_acked_cleanup,priority:2"`
}

func (MessageOutbox) TableName() string { return "message_outbox" }
