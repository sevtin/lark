package po

// WalletOrder 对应wallet_order表；资金记录不软删除。
type WalletOrder struct {
	// 订单ID，雪花ID，对外订单号使用其十进制字符串
	OrderID uint64 `json:"order_id,string" gorm:"column:order_id;type:bigint unsigned;primaryKey;index:idx_uid_orders,priority:3;index:idx_expiring_orders,priority:3;not null;default:0"`
	// 下单用户UID
	UID uint64 `json:"uid,string" gorm:"column:uid;type:bigint unsigned;uniqueIndex:uniq_uid_request,priority:1;index:idx_uid_orders,priority:1;not null;default:0"`
	// 36字符小写规范UUID，下单请求幂等键，同用户唯一
	RequestID string `json:"request_id,string" gorm:"column:request_id;type:varbinary(36);uniqueIndex:uniq_uid_request,priority:2;not null;default:"`
	// 规范化下单参数SHA-256摘要，同键重试必须一致
	RequestHash string `json:"-" gorm:"column:request_hash;type:char(64);not null;default:"`
	// 1:钱包充值 2:商品购买
	OrderType uint32 `json:"order_type" gorm:"column:order_type;type:tinyint unsigned;not null;default:0"`
	// 充值入账钱包ID；商品购买为0，充值不得为0
	WalletID uint64 `json:"wallet_id,string" gorm:"column:wallet_id;type:bigint unsigned;not null;default:0"`
	// 支付币种，ISO 4217代码
	Currency string `json:"currency" gorm:"column:currency;type:char(3);not null;default:"`
	// 优惠前总金额，分
	TotalAmount uint64 `json:"total_amount" gorm:"column:total_amount;type:bigint unsigned;not null;default:0"`
	// 优惠总金额，分，不得大于总金额
	DiscountAmount uint64 `json:"discount_amount" gorm:"column:discount_amount;type:bigint unsigned;not null;default:0"`
	// 应付金额，分，等于total_amount-discount_amount
	PayableAmount uint64 `json:"payable_amount" gorm:"column:payable_amount;type:bigint unsigned;not null;default:0"`
	// 实付金额，分，成功后取自可信支付结果
	PaidAmount uint64 `json:"paid_amount" gorm:"column:paid_amount;type:bigint unsigned;not null;default:0"`
	// 本订单接受的支付尝试ID；0:尚未接受，额外成功尝试另行退款
	PaidPaymentID uint64 `json:"paid_payment_id,string" gorm:"column:paid_payment_id;type:bigint unsigned;not null;default:0"`
	// 已成功退款金额，分，不得超过实付金额
	RefundedAmount uint64 `json:"refunded_amount" gorm:"column:refunded_amount;type:bigint unsigned;not null;default:0"`
	// 0:待支付 1:已支付 2:已关闭 3:部分退款 4:全部退款；异常迟到支付须查询并退款
	Status uint32 `json:"status" gorm:"column:status;type:tinyint unsigned;index:idx_expiring_orders,priority:1;not null;default:0"`
	// 下单平台，沿用项目平台枚举；0:未知
	SourcePlatform uint32 `json:"source_platform" gorm:"column:source_platform;type:tinyint unsigned;not null;default:0"`
	// 成功支付获赠积分，退款扣回规则由业务定义
	GiftPoints uint64 `json:"gift_points" gorm:"column:gift_points;type:bigint unsigned;not null;default:0"`
	// 成功支付获赠成长值
	GiftGrowth uint64 `json:"gift_growth" gorm:"column:gift_growth;type:bigint unsigned;not null;default:0"`
	// 订单标题
	Subject string `json:"subject" gorm:"column:subject;type:varchar(256);not null;default:"`
	// 订单备注
	Remark string `json:"remark" gorm:"column:remark;type:varchar(500);not null;default:"`
	// 支付截止时间，毫秒
	ExpiresTs uint64 `json:"expires_ts" gorm:"column:expires_ts;type:bigint unsigned;index:idx_expiring_orders,priority:2;not null;default:0"`
	// 支付成功时间，毫秒；0:未支付
	PaidTs uint64 `json:"paid_ts" gorm:"column:paid_ts;type:bigint unsigned;not null;default:0"`
	// 关闭时间，毫秒；0:未关闭
	ClosedTs uint64 `json:"closed_ts" gorm:"column:closed_ts;type:bigint unsigned;not null;default:0"`
	// 创建时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;index:idx_uid_orders,priority:2;not null;default:0"`
	// 更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
}

func (WalletOrder) TableName() string { return "wallet_order" }
