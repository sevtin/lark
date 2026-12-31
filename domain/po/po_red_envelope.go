package po

// RedEnvelope 对应red_envelope表；资金记录不软删除。
type RedEnvelope struct {
	// 红包ID，雪花ID
	EnvelopeID uint64 `json:"envelope_id,string" gorm:"column:envelope_id;type:bigint unsigned;primaryKey;index:idx_sender_envelopes,priority:3;index:idx_conv_envelopes,priority:3;index:idx_wallet_envelopes,priority:3;index:idx_expiring_envelopes,priority:3;index:idx_returning_envelopes,priority:3;not null;default:0"`
	// 发送人UID
	SenderUID uint64 `json:"sender_uid,string" gorm:"column:sender_uid;type:bigint unsigned;uniqueIndex:uniq_sender_request,priority:1;index:idx_sender_envelopes,priority:1;not null;default:0"`
	// 出资钱包ID，资产类型及币种以钱包为准
	SenderWalletID uint64 `json:"sender_wallet_id,string" gorm:"column:sender_wallet_id;type:bigint unsigned;index:idx_wallet_envelopes,priority:1;not null;default:0"`
	// 36字符小写规范UUID，发送请求幂等键，同发送人唯一，重试不得换号
	RequestID string `json:"request_id,string" gorm:"column:request_id;type:varbinary(36);uniqueIndex:uniq_sender_request,priority:2;not null;default:"`
	// 规范化业务参数SHA-256摘要，同请求键不得更换参数
	RequestHash string `json:"-" gorm:"column:request_hash;type:char(64);not null;default:"`
	// 所属会话ID，关联conversation.conv_id
	ConvID uint64 `json:"conv_id,string" gorm:"column:conv_id;type:bigint unsigned;index:idx_conv_envelopes,priority:1;not null;default:0"`
	// 发送平台，沿用消息平台枚举；0:未知
	SenderPlatform uint32 `json:"sender_platform" gorm:"column:sender_platform;type:tinyint unsigned;not null;default:0"`
	// 分配方式；1:等额 2:随机
	EnvelopeType uint32 `json:"envelope_type" gorm:"column:envelope_type;type:tinyint unsigned;not null;default:0"`
	// 领取范围；1:私聊对方 2:群内有效成员 3:群内指定成员
	ReceiverType uint32 `json:"receiver_type" gorm:"column:receiver_type;type:tinyint unsigned;not null;default:0"`
	// 总金额，最小资产单位，必须为正
	TotalAmount uint64 `json:"total_amount" gorm:"column:total_amount;type:bigint unsigned;not null;default:0"`
	// 总份数，必须为正
	TotalCount uint32 `json:"total_count" gorm:"column:total_count;type:int unsigned;not null;default:0"`
	// 已支付且尚未领取或退回的待分配资金；未支付和已结束为0
	RemainingAmount uint64 `json:"remaining_amount" gorm:"column:remaining_amount;type:bigint unsigned;not null;default:0"`
	// 已支付且尚未领取或退回的份数；未支付和已结束为0
	RemainingCount uint32 `json:"remaining_count" gorm:"column:remaining_count;type:int unsigned;not null;default:0"`
	// 实际成功退回原出资钱包的金额；0:尚未退回，状态4时保存最终金额
	RefundedAmount uint64 `json:"refunded_amount" gorm:"column:refunded_amount;type:bigint unsigned;not null;default:0"`
	// 实际成功退回的未领取份数；0:尚未退回，状态4时保存最终份数
	RefundedCount uint32 `json:"refunded_count" gorm:"column:refunded_count;type:int unsigned;not null;default:0"`
	// 祝福语
	Wishing string `json:"wishing" gorm:"column:wishing;type:varchar(128);not null;default:恭喜发财"`
	// 0:待支付 1:可领取 2:已领完 3:待退回 4:已退回 5:已关闭且未支付
	Status uint32 `json:"status" gorm:"column:status;type:tinyint unsigned;index:idx_wallet_envelopes,priority:2;index:idx_expiring_envelopes,priority:1;index:idx_returning_envelopes,priority:1;not null;default:0"`
	// 领取截止时间，毫秒，必须为正；到期即禁止领取，不依赖扫描器
	ExpiresTs uint64 `json:"expires_ts" gorm:"column:expires_ts;type:bigint unsigned;index:idx_expiring_envelopes,priority:2;not null;default:0"`
	// 退回执行重试次数，仅待退回状态使用
	RetryCount uint32 `json:"retry_count" gorm:"column:retry_count;type:int unsigned;not null;default:0"`
	// 下次退回执行时间，毫秒；0:可立即执行，仅状态3使用
	NextRetryTs uint64 `json:"next_retry_ts" gorm:"column:next_retry_ts;type:bigint unsigned;index:idx_returning_envelopes,priority:2;not null;default:0"`
	// 出资钱包扣款成功时间，毫秒；0:未支付
	PaidTs uint64 `json:"paid_ts" gorm:"column:paid_ts;type:bigint unsigned;not null;default:0"`
	// 领完、退回或关闭的终态时间，毫秒；0:未结束
	FinishedTs uint64 `json:"finished_ts" gorm:"column:finished_ts;type:bigint unsigned;not null;default:0"`
	// 创建时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;index:idx_sender_envelopes,priority:2;index:idx_conv_envelopes,priority:2;not null;default:0"`
	// 更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
}

func (RedEnvelope) TableName() string { return "red_envelope" }
