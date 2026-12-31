package po

// WalletOutbox 对应wallet_outbox表；资金记录不软删除。
type WalletOutbox struct {
	// 事件ID，雪花ID，供发布重试及消费去重
	EventID uint64 `json:"event_id,string" gorm:"column:event_id;type:bigint unsigned;primaryKey;index:idx_dispatch,priority:3;not null;default:0"`
	// 1:红包支付完成 2:红包领取完成 3:红包退回完成 4:充值入账完成 5:测试提现完成 6:转账出资完成 7:转账领取完成 8:转账退回完成
	EventType uint32 `json:"event_type" gorm:"column:event_type;type:tinyint unsigned;uniqueIndex:uniq_biz_event,priority:1;not null;default:0"`
	// 按event_type关联业务ID；1和3为envelope_id，2为claim_id，4为payment_id，5为withdrawal_id，6至8为transfer_id
	BizID uint64 `json:"biz_id,string" gorm:"column:biz_id;type:bigint unsigned;uniqueIndex:uniq_biz_event,priority:2;not null;default:0"`
	// 事件不可变快照，红包领取事件须含envelope_id和claim_id；不保存凭证或展开全群名单，协议接入时定义
	Payload string `json:"-" gorm:"column:payload;type:json;not null;default:(JSON_OBJECT())"`
	// 0:待投递或租约中 1:已投递 2:暂停并告警，禁止静默丢弃
	DeliveryStatus uint32 `json:"delivery_status" gorm:"column:delivery_status;type:tinyint unsigned;index:idx_dispatch,priority:1;not null;default:0"`
	// 下次可抢占时间或租约到期时间，毫秒；0:可立即执行
	AvailableTs uint64 `json:"available_ts" gorm:"column:available_ts;type:bigint unsigned;index:idx_dispatch,priority:2;not null;default:0"`
	// 每次抢占的新UUID，完成及重试须匹配此token，防止旧worker回写
	ClaimToken []byte `json:"-" gorm:"column:claim_token;type:binary(16);default:NULL"`
	// 抢占尝试次数
	Attempts uint32 `json:"attempts" gorm:"column:attempts;type:int unsigned;not null;default:0"`
	// 发布确认时间，毫秒；0:未确认，不表示客户端收到
	AckedTs uint64 `json:"acked_ts" gorm:"column:acked_ts;type:bigint unsigned;not null;default:0"`
	// 与资金业务同事务创建的时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
}

func (WalletOutbox) TableName() string { return "wallet_outbox" }
