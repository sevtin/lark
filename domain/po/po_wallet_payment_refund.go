package po

// WalletPaymentRefund 对应wallet_payment_refund表；资金记录不软删除。
type WalletPaymentRefund struct {
	// 退款ID，雪花ID，作为渠道商户退款单号
	RefundID uint64 `json:"refund_id,string" gorm:"column:refund_id;type:bigint unsigned;primaryKey;index:idx_pending_refunds,priority:3;not null;default:0"`
	// 原支付尝试ID，支持多笔部分退款
	PaymentID uint64 `json:"payment_id,string" gorm:"column:payment_id;type:bigint unsigned;uniqueIndex:uniq_payment_request,priority:1;not null;default:0"`
	// 原支付渠道快照，必须与wallet_payment一致
	PayChannel uint32 `json:"pay_channel" gorm:"column:pay_channel;type:tinyint unsigned;uniqueIndex:uniq_channel_refund,priority:1;not null;default:0"`
	// 原支付商户快照，用于渠道退款号唯一约束
	MerchantID string `json:"merchant_id,string" gorm:"column:merchant_id;type:varchar(64);uniqueIndex:uniq_channel_refund,priority:2;not null;default:"`
	// 36字符小写规范UUID，退款请求幂等键，同支付单唯一，重试复用原单
	RequestID string `json:"request_id,string" gorm:"column:request_id;type:varbinary(36);uniqueIndex:uniq_payment_request,priority:2;not null;default:"`
	// 1:正常订单退款 2:重复支付退回 3:已关闭订单的迟到支付退回
	RefundType uint32 `json:"refund_type" gorm:"column:refund_type;type:tinyint unsigned;not null;default:0"`
	// 本次退款实际冻结的钱包ID；0:无钱包入账故无需扣回，创建后不可变
	WalletID uint64 `json:"wallet_id,string" gorm:"column:wallet_id;type:bigint unsigned;not null;default:0"`
	// 退款金额，分，必须为正，不得超出可退款金额
	Amount uint64 `json:"amount" gorm:"column:amount;type:bigint unsigned;not null;default:0"`
	// 渠道退款号；NULL:未取得，按原支付渠道及商户唯一
	ChannelRefundNo *string `json:"channel_refund_no" gorm:"column:channel_refund_no;type:varchar(128);uniqueIndex:uniq_channel_refund,priority:3;default:NULL"`
	// 0:待处理 1:处理中或结果未知 2:成功 3:明确关闭 4:异常待处理；仅3释放占额，4保留已冻结资金
	Status uint32 `json:"status" gorm:"column:status;type:tinyint unsigned;index:idx_pending_refunds,priority:1;not null;default:0"`
	// 渠道原始退款状态，如PROCESSING、SUCCESS、CLOSED、ABNORMAL；不据此跳过业务状态核验
	ChannelStatus string `json:"channel_status" gorm:"column:channel_status;type:varchar(64);not null;default:"`
	// 退款原因
	Reason string `json:"reason" gorm:"column:reason;type:varchar(255);not null;default:"`
	// 下次提交或查询时间，毫秒；0:可立即执行
	NextQueryTs uint64 `json:"next_query_ts" gorm:"column:next_query_ts;type:bigint unsigned;index:idx_pending_refunds,priority:2;not null;default:0"`
	// 渠道确认成功时间，毫秒；0:未成功
	RefundedTs uint64 `json:"refunded_ts" gorm:"column:refunded_ts;type:bigint unsigned;not null;default:0"`
	// 创建时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
	// 更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
}

func (WalletPaymentRefund) TableName() string { return "wallet_payment_refund" }
