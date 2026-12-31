package po

// UserConfig maps user_config; schema is managed by scripts/mysql/schema_user.sql.
type UserConfig struct {
	// 用户配置ID，雪花ID
	ConfigID int64 `gorm:"column:config_id;type:bigint unsigned;primaryKey;not null" json:"config_id,string"`
	// 所属用户UID
	UID int64 `gorm:"column:uid;type:bigint unsigned;not null;uniqueIndex:uniq_uid" json:"uid,string"`
	// 好友申请策略；0:允许直接添加 1:需要验证 2:禁止添加
	FriendPolicy uint32 `gorm:"column:friend_policy;type:tinyint unsigned;not null;default:1" json:"friend_policy"`
	// 是否允许通过手机号搜索；0:否 1:是
	AllowPhoneSearch bool `gorm:"column:allow_phone_search;type:tinyint unsigned;not null;default:1" json:"allow_phone_search"`
	// 是否允许通过账户ID搜索；0:否 1:是
	AllowAccountIDSearch bool `gorm:"column:allow_account_id_search;type:tinyint unsigned;not null;default:1" json:"allow_account_id_search"`
	// 是否开启消息通知；0:否 1:是
	NotifyEnabled bool `gorm:"column:notify_enabled;type:tinyint unsigned;not null;default:1" json:"notify_enabled"`
	// 通知是否展示消息内容；0:否 1:是
	NotifyPreview bool `gorm:"column:notify_preview;type:tinyint unsigned;not null;default:1" json:"notify_preview"`
	// 创建时间，毫秒
	CreatedTs int64 `gorm:"column:created_ts;type:bigint unsigned;not null;default:0" json:"created_ts"`
	// 更新时间，毫秒
	UpdatedTs int64 `gorm:"column:updated_ts;type:bigint unsigned;not null;default:0" json:"updated_ts"`
	// 删除时间，毫秒；0:未删除
	DeletedTs int64 `gorm:"column:deleted_ts;type:bigint unsigned;not null;default:0" json:"deleted_ts"`
}

func (UserConfig) TableName() string { return "user_config" }
