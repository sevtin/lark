package po

// WalletTransfer 对应wallet_transfer表；资金记录不软删除。
type WalletTransfer struct {
	// 转账ID，雪花ID
	TransferID uint64 `json:"transfer_id,string" gorm:"column:transfer_id;type:bigint unsigned;primaryKey;index:idx_sender_transfers,priority:3;index:idx_receiver_transfers,priority:3;index:idx_wallet_transfers,priority:3;index:idx_expiring_transfers,priority:3;index:idx_returning_transfers,priority:3;not null;default:0"`
	// 转账发送人UID
	SenderUID uint64 `json:"sender_uid,string" gorm:"column:sender_uid;type:bigint unsigned;uniqueIndex:uniq_sender_request,priority:1;index:idx_sender_transfers,priority:1;not null;default:0"`
	// 唯一收款人UID，由服务端核验会话及关系权限
	ReceiverUID uint64 `json:"receiver_uid,string" gorm:"column:receiver_uid;type:bigint unsigned;index:idx_receiver_transfers,priority:1;not null;default:0"`
	// 出资钱包ID，所属用户、资产和币种由服务端核验
	SenderWalletID uint64 `json:"sender_wallet_id,string" gorm:"column:sender_wallet_id;type:bigint unsigned;index:idx_wallet_transfers,priority:1;not null;default:0"`
	// 实际入账钱包ID；0:尚未领取，领取成功后固定
	ReceiverWalletID uint64 `json:"receiver_wallet_id,string" gorm:"column:receiver_wallet_id;type:bigint unsigned;not null;default:0"`
	// 36字符小写规范UUID，发起转账请求幂等键，同发送人唯一
	RequestID string `json:"request_id,string" gorm:"column:request_id;type:varbinary(36);uniqueIndex:uniq_sender_request,priority:2;not null;default:"`
	// 规范化会话、收款人、钱包、金额及备注等语义参数摘要
	RequestHash string `json:"-" gorm:"column:request_hash;type:char(64);not null;default:"`
	// 转账所属会话ID，不作为会话访问权限的证明
	ConvID uint64 `json:"conv_id,string" gorm:"column:conv_id;type:bigint unsigned;not null;default:0"`
	// 发送平台，沿用消息平台枚举；0:未知
	SenderPlatform uint32 `json:"sender_platform" gorm:"column:sender_platform;type:tinyint unsigned;not null;default:0"`
	// 转账总金额，最小货币单位，必须为正，整笔领取或退回
	Amount uint64 `json:"amount" gorm:"column:amount;type:bigint unsigned;not null;default:0"`
	// 转账备注，不保存支付密码等凭证
	Remark string `json:"remark" gorm:"column:remark;type:varchar(255);not null;default:"`
	// 1:待领取 2:已领取 3:退回已受理 4:已退回；没有未出资记录
	TransferStatus uint32 `json:"transfer_status" gorm:"column:transfer_status;type:tinyint unsigned;index:idx_wallet_transfers,priority:2;index:idx_expiring_transfers,priority:1;index:idx_returning_transfers,priority:1;not null;default:1"`
	// 确认收款截止时间，毫秒；出资成功时间加24小时，由服务端生成
	ExpiresTs uint64 `json:"expires_ts" gorm:"column:expires_ts;type:bigint unsigned;index:idx_expiring_transfers,priority:2;not null;default:0"`
	// 收款钱包成功入账时间，毫秒；0:未领取
	ReceivedTs uint64 `json:"received_ts" gorm:"column:received_ts;type:bigint unsigned;not null;default:0"`
	// 0:未受理退回 1:收款人主动退还 2:超时未收款自动退回；仅首次受理写入
	RefundType uint32 `json:"refund_type" gorm:"column:refund_type;type:tinyint unsigned;not null;default:0"`
	// 首次退回受理时间，毫秒；0:未受理，不因触发来源变化或重试改写
	RefundRequestedTs uint64 `json:"refund_requested_ts" gorm:"column:refund_requested_ts;type:bigint unsigned;not null;default:0"`
	// 原出资钱包成功入账时间，毫秒；0:未退回
	RefundedTs uint64 `json:"refunded_ts" gorm:"column:refunded_ts;type:bigint unsigned;not null;default:0"`
	// 已受理退回的执行重试次数，仅状态3使用
	RetryCount uint32 `json:"retry_count" gorm:"column:retry_count;type:int unsigned;not null;default:0"`
	// 下次退回执行时间，毫秒；0:可立即执行
	NextRetryTs uint64 `json:"next_retry_ts" gorm:"column:next_retry_ts;type:bigint unsigned;index:idx_returning_transfers,priority:2;not null;default:0"`
	// 转账出资成功时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;index:idx_sender_transfers,priority:2;index:idx_receiver_transfers,priority:2;not null;default:0"`
	// 更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
}

func (WalletTransfer) TableName() string { return "wallet_transfer" }
