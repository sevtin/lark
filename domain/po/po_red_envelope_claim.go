package po

// RedEnvelopeClaim 对应red_envelope_claim表；资金记录不软删除。
type RedEnvelopeClaim struct {
	// 领取ID，雪花ID，同时作为接收钱包入账流水业务ID
	ClaimID uint64 `json:"claim_id,string" gorm:"column:claim_id;type:bigint unsigned;primaryKey;index:idx_receiver_claims,priority:3;index:idx_envelope_claims,priority:3;not null;default:0"`
	// 红包ID
	EnvelopeID uint64 `json:"envelope_id,string" gorm:"column:envelope_id;type:bigint unsigned;uniqueIndex:uniq_envelope_receiver,priority:1;uniqueIndex:uniq_envelope_share,priority:1;index:idx_envelope_claims,priority:1;not null;default:0"`
	// 实际领取份号，关联红包预分配明细，必须为正
	ShareNo uint32 `json:"share_no" gorm:"column:share_no;type:int unsigned;uniqueIndex:uniq_envelope_share,priority:2;not null;default:0"`
	// 领取人UID，同一红包仅成功领取一次
	ReceiverUID uint64 `json:"receiver_uid,string" gorm:"column:receiver_uid;type:bigint unsigned;uniqueIndex:uniq_envelope_receiver,priority:2;index:idx_receiver_claims,priority:1;not null;default:0"`
	// 入账钱包ID，必须与出资钱包同资产同币种
	ReceiverWalletID uint64 `json:"receiver_wallet_id,string" gorm:"column:receiver_wallet_id;type:bigint unsigned;not null;default:0"`
	// 实际领取金额，最小资产单位，必须为正
	Amount uint64 `json:"amount" gorm:"column:amount;type:bigint unsigned;not null;default:0"`
	// 成功领取时间，毫秒
	ClaimedTs uint64 `json:"claimed_ts" gorm:"column:claimed_ts;type:bigint unsigned;index:idx_receiver_claims,priority:2;index:idx_envelope_claims,priority:2;not null;default:0"`
}

func (RedEnvelopeClaim) TableName() string { return "red_envelope_claim" }
