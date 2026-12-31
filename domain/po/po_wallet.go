package po

// Wallet 对应wallet表；资金记录不软删除。
type Wallet struct {
	// 钱包ID，雪花ID
	WalletID uint64 `json:"wallet_id,string" gorm:"column:wallet_id;type:bigint unsigned;primaryKey;not null;default:0"`
	// 所属用户UID
	UID uint64 `json:"uid,string" gorm:"column:uid;type:bigint unsigned;uniqueIndex:uniq_uid_asset,priority:1;not null;default:0"`
	// 1:货币 2:钻石 3:金币 4:银币 5:铜币 6:积分
	AssetType uint32 `json:"asset_type" gorm:"column:asset_type;type:tinyint unsigned;uniqueIndex:uniq_uid_asset,priority:2;not null;default:0"`
	// 货币使用ISO 4217代码，如CNY；非货币资产为空字符串
	Currency string `json:"currency" gorm:"column:currency;type:char(3);uniqueIndex:uniq_uid_asset,priority:3;not null;default:"`
	// 可用余额，最小资产单位，不含冻结金额
	Balance uint64 `json:"balance" gorm:"column:balance;type:bigint unsigned;not null;default:0"`
	// 冻结余额，最小资产单位，用于充值退款等；不含已支付红包资金
	FrozenAmount uint64 `json:"frozen_amount" gorm:"column:frozen_amount;type:bigint unsigned;not null;default:0"`
	// 0:禁用 1:正常 2:限制用户支出；系统解冻及结算另按业务规则处理
	Status uint32 `json:"status" gorm:"column:status;type:tinyint unsigned;not null;default:1"`
	// 余额版本，每条本钱包流水对应一次递增
	Ver uint64 `json:"ver" gorm:"column:ver;type:bigint unsigned;not null;default:0"`
	// 创建时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
	// 更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
}

func (Wallet) TableName() string { return "wallet" }
