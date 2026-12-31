package po

type GroupNotice struct {
	// 群公告ID，雪花ID
	NoticeId uint64 `json:"notice_id,string" gorm:"column:notice_id;type:bigint unsigned;primaryKey;not null"`
	// 群会话ID
	ConvId uint64 `json:"conv_id,string" gorm:"column:conv_id;type:bigint unsigned;not null;uniqueIndex:uniq_conv,priority:1"`
	// 当前公告正文；空字符串表示清空公告
	Content string `json:"content" gorm:"column:content;type:text;not null"`
	// 最近发布/编辑公告的用户UID
	PublisherUid uint64 `json:"publisher_uid,string" gorm:"column:publisher_uid;type:bigint unsigned;not null"`
	// 公告版本，每次更新递增，按期望版本CAS更新
	Ver uint64 `json:"ver" gorm:"column:ver;type:bigint unsigned;not null;default:1"`
	// 首次创建时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
	// 更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
	// 删除时间，毫秒；0:未删除
	DeletedTs uint64 `json:"deleted_ts" gorm:"column:deleted_ts;type:bigint unsigned;not null;default:0"`
}

func (GroupNotice) TableName() string { return "group_notice" }
