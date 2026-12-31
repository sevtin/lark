package po

// WalletPayment 对应wallet_payment表；资金记录不软删除。
type WalletPayment struct {
	// 支付尝试ID，雪花ID，作为渠道商户支付单号
	PaymentID uint64 `json:"payment_id,string" gorm:"column:payment_id;type:bigint unsigned;primaryKey;index:idx_order_payments,priority:2;index:idx_pending_payments,priority:3;not null;default:0"`
	// 所属订单ID，同一订单允许多次支付尝试
	OrderID uint64 `json:"order_id,string" gorm:"column:order_id;type:bigint unsigned;uniqueIndex:uniq_order_request,priority:1;index:idx_order_payments,priority:1;not null;default:0"`
	// 36字符小写规范UUID，创建支付尝试的请求幂等键，同订单唯一，网络重试复用原键
	RequestID string `json:"request_id,string" gorm:"column:request_id;type:varbinary(36);uniqueIndex:uniq_order_request,priority:2;not null;default:"`
	// 1:支付宝 2:微信 3:银联 4:PayPal 5:测试模拟，仅测试环境允许
	PayChannel uint32 `json:"pay_channel" gorm:"column:pay_channel;type:tinyint unsigned;uniqueIndex:uniq_channel_trade,priority:1;not null;default:0"`
	// 渠道商户账号标识，不保存密钥
	MerchantID string `json:"merchant_id,string" gorm:"column:merchant_id;type:varchar(64);uniqueIndex:uniq_channel_trade,priority:2;not null;default:"`
	// 渠道交易号；NULL:尚未取得，按渠道及商户唯一
	ChannelTradeNo *string `json:"channel_trade_no" gorm:"column:channel_trade_no;type:varchar(128);uniqueIndex:uniq_channel_trade,priority:3;default:NULL"`
	// 支付币种，必须与订单一致
	Currency string `json:"currency" gorm:"column:currency;type:char(3);not null;default:"`
	// 本次请求金额，分
	Amount uint64 `json:"amount" gorm:"column:amount;type:bigint unsigned;not null;default:0"`
	// 渠道确认实付金额，分
	PaidAmount uint64 `json:"paid_amount" gorm:"column:paid_amount;type:bigint unsigned;not null;default:0"`
	// 0:待发起 1:处理中或结果未知 2:成功 3:已关闭 4:明确失败；超时不得直接记失败
	Status uint32 `json:"status" gorm:"column:status;type:tinyint unsigned;index:idx_pending_payments,priority:1;not null;default:0"`
	// 渠道原始状态，供查询及对账
	ChannelStatus string `json:"channel_status" gorm:"column:channel_status;type:varchar(64);not null;default:"`
	// 渠道确认成功时间，毫秒；0:未支付
	PaidTs uint64 `json:"paid_ts" gorm:"column:paid_ts;type:bigint unsigned;not null;default:0"`
	// 最近通过验签的回调时间，毫秒；0:无回调
	NotifiedTs uint64 `json:"notified_ts" gorm:"column:notified_ts;type:bigint unsigned;not null;default:0"`
	// 下次主动查询时间，毫秒；0:可立即查询
	NextQueryTs uint64 `json:"next_query_ts" gorm:"column:next_query_ts;type:bigint unsigned;index:idx_pending_payments,priority:2;not null;default:0"`
	// 创建时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
	// 更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
}

func (WalletPayment) TableName() string { return "wallet_payment" }
