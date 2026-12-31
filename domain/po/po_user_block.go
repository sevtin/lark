package po

type UserBlock struct {
	// 黑名单关系ID，雪花ID
	BlockId uint64 `json:"block_id,string" gorm:"column:block_id;type:bigint unsigned;primaryKey;not null;index:idx_uid_blocks,priority:3"`
	// 拉黑操作人UID
	Uid uint64 `json:"uid,string" gorm:"column:uid;type:bigint unsigned;not null;uniqueIndex:uniq_uid_blocked,priority:1;index:idx_uid_blocks,priority:1"`
	// 被拉黑用户UID，不允许等于uid
	BlockedUid uint64 `json:"blocked_uid,string" gorm:"column:blocked_uid;type:bigint unsigned;not null;uniqueIndex:uniq_uid_blocked,priority:2"`
	// 首次拉黑时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
	// 更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
	// 解除拉黑时间，毫秒；0:拉黑中
	DeletedTs uint64 `json:"deleted_ts" gorm:"column:deleted_ts;type:bigint unsigned;not null;default:0;index:idx_uid_blocks,priority:2"`
}

func (UserBlock) TableName() string { return "user_block" }
