package po

const (
	// UserListTypeFriend 表示好友列表。
	UserListTypeFriend uint32 = 1
	// UserListTypeGroup 表示本人参加的群列表。
	UserListTypeGroup uint32 = 2
)

type UserListState struct {
	// 同步状态ID，雪花ID；重建同步流时重新生成，作为游标代次
	StateId uint64 `json:"state_id,string" gorm:"column:state_id;type:bigint unsigned;primaryKey;not null"`
	// 所属用户UID，也是分片路由键
	Uid uint64 `json:"uid,string" gorm:"column:uid;type:bigint unsigned;not null;uniqueIndex:uniq_uid_list,priority:1"`
	// 列表类型；1:好友 2:参加的群，不包含私聊及隐藏会话状态
	ListType uint32 `json:"list_type" gorm:"column:list_type;type:tinyint unsigned;not null;uniqueIndex:uniq_uid_list,priority:2"`
	// 最新已提交变更版本；在持有本行排他锁的事务中递增
	Ver uint64 `json:"ver" gorm:"column:ver;type:bigint unsigned;not null;default:0"`
	// 增量有效下界；好友已清理墓碑的版本上界，群已清理墓碑版本的上界；cursor小于此值必须重新全量
	FloorVer uint64 `json:"floor_ver" gorm:"column:floor_ver;type:bigint unsigned;not null;default:0"`
	// 创建时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
	// 最近变更或清理时间，毫秒，不作为同步游标
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
}

func (UserListState) TableName() string { return "user_list_state" }
