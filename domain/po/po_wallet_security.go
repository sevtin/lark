package po

// WalletSecurity 对应wallet_security表；资金记录不软删除。
type WalletSecurity struct {
	// 用户UID，一人一条，与资产钱包分离
	UID uint64 `json:"uid,string" gorm:"column:uid;type:bigint unsigned;primaryKey;not null;default:0"`
	// 带盐自描述慢哈希，含算法及参数；空字符串:未设置
	PayPasswordHash string `json:"-" gorm:"column:pay_password_hash;type:varchar(255);not null;default:"`
	// 支付凭证版本，设置或重置时递增
	PasswordVer uint64 `json:"password_ver" gorm:"column:password_ver;type:bigint unsigned;not null;default:0"`
	// 创建时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
	// 更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
}

func (WalletSecurity) TableName() string { return "wallet_security" }
