package po

// UserSession maps user_session; schema is managed by scripts/mysql/schema_user.sql.
type UserSession struct {
	// 登录会话ID，雪花ID
	SessionID int64 `gorm:"column:session_id;type:bigint unsigned;primaryKey;not null;index:idx_uid_sessions,priority:5;index:idx_expires,priority:2" json:"session_id,string"`
	// 所属用户UID
	UID int64 `gorm:"column:uid;type:bigint unsigned;not null;uniqueIndex:uniq_uid_device,priority:1;index:idx_uid_sessions,priority:1" json:"uid,string"`
	// 设备ID，区分大小写
	DeviceID string `gorm:"column:device_id;type:varchar(64) CHARACTER SET ascii COLLATE ascii_bin;not null;uniqueIndex:uniq_uid_device,priority:3" json:"device_id"`
	// 登录平台；1 iOS、2 Android、3 macOS、4 Windows、5 Web
	Platform uint32 `gorm:"column:platform;type:tinyint unsigned;not null;uniqueIndex:uniq_uid_device,priority:2" json:"platform"`
	// 设备名称
	DeviceName string `gorm:"column:device_name;type:varchar(128);not null;default:''" json:"device_name"`
	// 客户端版本
	AppVer string `gorm:"column:app_ver;type:varchar(32);not null;default:''" json:"app_ver"`
	// RefreshToken的SHA-256摘要；登出/移除设备时清空，不保存明文令牌
	RefreshTokenHash *string `gorm:"column:refresh_token_hash;type:char(64) CHARACTER SET ascii COLLATE ascii_bin;uniqueIndex:uniq_refresh_token_hash" json:"-"`
	// 令牌版本；重新登录、登出、移除设备及改密时递增
	TokenVer uint64 `gorm:"column:token_ver;type:bigint unsigned;not null;default:1" json:"token_ver"`
	// 刷新令牌到期时间，毫秒；0:无有效令牌
	ExpiresTs int64 `gorm:"column:expires_ts;type:bigint unsigned;not null;default:0;index:idx_expires,priority:1" json:"expires_ts"`
	// 撤销时间，毫秒；0:未撤销
	RevokedTs int64 `gorm:"column:revoked_ts;type:bigint unsigned;not null;default:0;index:idx_uid_sessions,priority:3" json:"revoked_ts"`
	// 最近登录IP，支持IPv4和IPv6
	LoginIP string `gorm:"column:login_ip;type:varchar(45);not null;default:''" json:"login_ip"`
	// 最近登录时间，毫秒
	LoginTs int64 `gorm:"column:login_ts;type:bigint unsigned;not null;default:0" json:"login_ts"`
	// 最近活跃时间，毫秒
	ActiveTs int64 `gorm:"column:active_ts;type:bigint unsigned;not null;default:0;index:idx_uid_sessions,priority:4" json:"active_ts"`
	// 首次创建时间，毫秒
	CreatedTs int64 `gorm:"column:created_ts;type:bigint unsigned;not null;default:0" json:"created_ts"`
	// 更新时间，毫秒
	UpdatedTs int64 `gorm:"column:updated_ts;type:bigint unsigned;not null;default:0" json:"updated_ts"`
	// 设备移除时间，毫秒；0:未移除
	DeletedTs int64 `gorm:"column:deleted_ts;type:bigint unsigned;not null;default:0;index:idx_uid_sessions,priority:2" json:"deleted_ts"`
}

func (UserSession) TableName() string { return "user_session" }
