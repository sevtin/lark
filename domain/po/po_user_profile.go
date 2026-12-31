package po

// UserProfile maps user_profile; schema is managed by scripts/mysql/schema_user.sql.
type UserProfile struct {
	// 用户ID，关联user_account.uid，一对一
	UID int64 `gorm:"column:uid;type:bigint unsigned;primaryKey;not null" json:"uid,string"`
	// 昵称
	Nickname string `gorm:"column:nickname;type:varchar(64);not null;default:''" json:"nickname"`
	// 个性签名
	Bio string `gorm:"column:bio;type:varchar(255);not null;default:''" json:"bio"`
	// 名
	FirstName string `gorm:"column:first_name;type:varchar(32);not null;default:''" json:"first_name"`
	// 姓
	LastName string `gorm:"column:last_name;type:varchar(32);not null;default:''" json:"last_name"`
	// 性别
	Gender uint32 `gorm:"column:gender;type:tinyint unsigned;not null;default:0" json:"gender"`
	// 出生日期（YYYY-MM-DD），NULL表示未填写
	BirthDate *string `gorm:"column:birth_date;type:date" json:"birth_date"`
	// 城市ID
	CityID int32 `gorm:"column:city_id;type:int;not null;default:0" json:"city_id"`
	// 时区
	Timezone string `gorm:"column:timezone;type:varchar(64);not null;default:''" json:"timezone"`
	// 头像小图 72*72
	AvatarSmall string `gorm:"column:avatar_small;type:varchar(160);not null;default:''" json:"avatar_small"`
	// 头像中图 240*240
	AvatarMedium string `gorm:"column:avatar_medium;type:varchar(160);not null;default:''" json:"avatar_medium"`
	// 头像大图 640*640
	AvatarLarge string `gorm:"column:avatar_large;type:varchar(160);not null;default:''" json:"avatar_large"`
	// 创建时间，Unix 毫秒
	CreatedTs int64 `gorm:"column:created_ts;type:bigint;not null;default:0" json:"created_ts"`
	// 更新时间，Unix 毫秒
	UpdatedTs int64 `gorm:"column:updated_ts;type:bigint;not null;default:0" json:"updated_ts"`
	// 删除时间，Unix 毫秒；0 表示未删除
	DeletedTs int64 `gorm:"column:deleted_ts;type:bigint;not null;default:0" json:"deleted_ts"`
}

func (UserProfile) TableName() string { return "user_profile" }
