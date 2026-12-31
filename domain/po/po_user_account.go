package po

// UserAccount maps user_account; schema is managed by scripts/mysql/schema_user.sql.
type UserAccount struct {
	// 用户ID，MySQL自增，从100000开始
	UID int64 `gorm:"column:uid;type:bigint unsigned;primaryKey;autoIncrement;not null" json:"uid,string"`
	// 账户ID，用户设置；NULL:未设置，有效账户中唯一
	AccountID *string `gorm:"column:account_id;type:varchar(32);uniqueIndex:uniq_account_id,priority:1" json:"account_id"`
	// 密码的32位小写MD5，不保存明文；空字符串表示未设置密码
	PasswordHash string `gorm:"column:password_hash;type:varchar(255);not null;default:''" json:"-"`
	// 注册设备ID
	DeviceID string `gorm:"column:device_id;type:varchar(40);not null;default:''" json:"device_id"`
	// 用户状态；0 正常，其他状态禁止登录
	UserStatus uint32 `gorm:"column:user_status;type:tinyint unsigned;not null;default:0" json:"user_status"`
	// Email
	Email string `gorm:"column:email;type:varchar(64);not null;default:''" json:"email"`
	// 手机号国家码，含+前缀，如+86、+81
	CountryCode string `gorm:"column:country_code;type:varchar(4);not null;default:'';uniqueIndex:uniq_phone,priority:1" json:"country_code"`
	// 规范化手机号；NULL:未绑定，同一国家码下唯一，注销不自动释放
	Phone *string `gorm:"column:phone;type:varchar(32);uniqueIndex:uniq_phone,priority:2" json:"phone"`
	// 注册平台；1 iOS、2 Android、3 macOS、4 Windows、5 Web
	RegPlatform uint32 `gorm:"column:reg_platform;type:tinyint unsigned;not null;default:0" json:"reg_platform"`
	// 创建时间，Unix 毫秒
	CreatedTs int64 `gorm:"column:created_ts;type:bigint;not null;default:0" json:"created_ts"`
	// 更新时间，Unix 毫秒
	UpdatedTs int64 `gorm:"column:updated_ts;type:bigint;not null;default:0" json:"updated_ts"`
	// 删除时间，Unix 毫秒；0 表示未删除
	DeletedTs int64 `gorm:"column:deleted_ts;type:bigint;not null;default:0" json:"deleted_ts"`
	// 有效账户唯一标记；注销后为NULL，释放账户ID
	ActiveFlag *uint8 `gorm:"column:active_flag;type:tinyint unsigned;->;uniqueIndex:uniq_account_id,priority:2" json:"-"`
}

func (UserAccount) TableName() string { return "user_account" }
