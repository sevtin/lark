package po

// WalletWithdrawal 对应wallet_withdrawal表；资金记录不软删除。
type WalletWithdrawal struct {
	// 测试提现ID，雪花ID
	WithdrawalID uint64 `json:"withdrawal_id,string" gorm:"column:withdrawal_id;type:bigint unsigned;primaryKey;index:idx_wallet_withdrawals,priority:3;not null;default:0"`
	// 提现用户UID，与扣款钱包归属一致
	UID uint64 `json:"uid,string" gorm:"column:uid;type:bigint unsigned;uniqueIndex:uniq_uid_request,priority:1;not null;default:0"`
	// 实际扣款的货币钱包ID，币种以钱包为准
	WalletID uint64 `json:"wallet_id,string" gorm:"column:wallet_id;type:bigint unsigned;index:idx_wallet_withdrawals,priority:1;not null;default:0"`
	// 36字符小写规范UUID，提现请求幂等键，同用户唯一，重试复用原键
	RequestID string `json:"request_id,string" gorm:"column:request_id;type:varbinary(36);uniqueIndex:uniq_uid_request,priority:2;not null;default:"`
	// 规范化钱包及金额等语义参数摘要，同请求键必须一致
	RequestHash string `json:"-" gorm:"column:request_hash;type:char(64);not null;default:"`
	// 成功扣款金额，最小货币单位，必须为正
	Amount uint64 `json:"amount" gorm:"column:amount;type:bigint unsigned;not null;default:0"`
	// 测试提现成功时间，毫秒，与扣款及流水同事务提交
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;index:idx_wallet_withdrawals,priority:2;not null;default:0"`
}

func (WalletWithdrawal) TableName() string { return "wallet_withdrawal" }
