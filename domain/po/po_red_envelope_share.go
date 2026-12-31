package po

// RedEnvelopeShare 对应red_envelope_share表；资金记录不软删除。
type RedEnvelopeShare struct {
	// 红包ID
	EnvelopeID uint64 `json:"envelope_id,string" gorm:"column:envelope_id;type:bigint unsigned;primaryKey;not null;default:0"`
	// 红包内份号，从1开始连续编号，出资后不变
	ShareNo uint32 `json:"share_no" gorm:"column:share_no;type:int unsigned;primaryKey;not null;default:0"`
	// 预分配金额，最小资产单位，必须为正，出资后不变
	Amount uint64 `json:"amount" gorm:"column:amount;type:bigint unsigned;not null;default:0"`
}

func (RedEnvelopeShare) TableName() string { return "red_envelope_share" }
