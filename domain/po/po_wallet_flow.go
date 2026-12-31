package po

// WalletFlow 对应wallet_flow表；资金记录不软删除。
type WalletFlow struct {
	// 流水ID，雪花ID
	FlowID uint64 `json:"flow_id,string" gorm:"column:flow_id;type:bigint unsigned;primaryKey;index:idx_wallet_flows,priority:3;index:idx_biz_flows,priority:3;not null;default:0"`
	// 变更钱包ID，用户及资产以钱包为准
	WalletID uint64 `json:"wallet_id,string" gorm:"column:wallet_id;type:bigint unsigned;uniqueIndex:uniq_biz_entry,priority:1;uniqueIndex:uniq_wallet_ver,priority:1;index:idx_wallet_flows,priority:1;not null;default:0"`
	// 1:红包支付 2:红包领取 3:红包退回 4:支付入账 5:支付退款 6:人工调账 7:测试提现 8:转账出资 9:转账领取 10:转账退回
	BizType uint32 `json:"biz_type" gorm:"column:biz_type;type:tinyint unsigned;uniqueIndex:uniq_biz_entry,priority:2;index:idx_biz_flows,priority:1;not null;default:0"`
	// 按biz_type关联业务ID；1和3为envelope_id，2为claim_id，4为payment_id，5为refund_id，6为调账ID，7为withdrawal_id，8至10为transfer_id
	BizID uint64 `json:"biz_id,string" gorm:"column:biz_id;type:bigint unsigned;uniqueIndex:uniq_biz_entry,priority:3;index:idx_biz_flows,priority:2;not null;default:0"`
	// 1:冻结 2:扣除冻结 3:可用入账 4:解冻 5:可用扣款
	EntryType uint32 `json:"entry_type" gorm:"column:entry_type;type:tinyint unsigned;uniqueIndex:uniq_biz_entry,priority:4;not null;default:0"`
	// 可用余额增减量，正增负减，最小资产单位
	BalanceDelta int64 `json:"balance_delta" gorm:"column:balance_delta;type:bigint;not null;default:0"`
	// 冻结余额增减量，正增负减，最小资产单位
	FrozenDelta int64 `json:"frozen_delta" gorm:"column:frozen_delta;type:bigint;not null;default:0"`
	// 变更前可用余额
	BalanceBefore uint64 `json:"balance_before" gorm:"column:balance_before;type:bigint unsigned;not null;default:0"`
	// 变更后可用余额
	BalanceAfter uint64 `json:"balance_after" gorm:"column:balance_after;type:bigint unsigned;not null;default:0"`
	// 变更前冻结余额
	FrozenBefore uint64 `json:"frozen_before" gorm:"column:frozen_before;type:bigint unsigned;not null;default:0"`
	// 变更后冻结余额
	FrozenAfter uint64 `json:"frozen_after" gorm:"column:frozen_after;type:bigint unsigned;not null;default:0"`
	// 本条流水提交后的wallet.ver，必须为正
	WalletVer uint64 `json:"wallet_ver" gorm:"column:wallet_ver;type:bigint unsigned;uniqueIndex:uniq_wallet_ver,priority:2;not null;default:0"`
	// 业务说明，不保存密码、令牌或完整支付回调
	Description string `json:"description" gorm:"column:description;type:varchar(500);not null;default:"`
	// 记账时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;index:idx_wallet_flows,priority:2;not null;default:0"`
}

func (WalletFlow) TableName() string { return "wallet_flow" }
