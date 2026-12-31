package po

type Friend struct {
	// 好友关系ID，雪花ID
	RelationId uint64 `json:"relation_id,string" gorm:"column:relation_id;type:bigint unsigned;primaryKey;not null;index:idx_uid_friends,priority:3"`
	// 所属用户UID
	Uid uint64 `json:"uid,string" gorm:"column:uid;type:bigint unsigned;not null;uniqueIndex:uniq_uid_friend,priority:1;index:idx_uid_friends,priority:1;index:idx_uid_ver,priority:1;index:idx_uid_conv,priority:1;index:idx_friend_owners,priority:3"`
	// 好友UID，不允许等于uid
	FriendUid uint64 `json:"friend_uid,string" gorm:"column:friend_uid;type:bigint unsigned;not null;uniqueIndex:uniq_uid_friend,priority:2;index:idx_uid_ver,priority:3;index:idx_friend_owners,priority:1"`
	// 双方私聊会话ID，关联conversation.conv_id；0:尚未建立私聊
	ConvId uint64 `json:"conv_id,string" gorm:"column:conv_id;type:bigint unsigned;not null;default:0;index:idx_uid_conv,priority:2"`
	// 本人设置的好友备注，不同步对方
	Remark string `json:"remark" gorm:"column:remark;type:varchar(64);not null;default:"`
	// 添加来源；0:未知 1:账户ID 2:手机号 3:群聊 4:名片
	Source uint32 `json:"source" gorm:"column:source;type:tinyint unsigned;not null;default:0"`
	// 本关系最近变更的user_list_state(uid,1).ver；0:存量全量基线，在线变更必须分配正版本
	Ver uint64 `json:"ver" gorm:"column:ver;type:bigint unsigned;not null;default:0;index:idx_uid_ver,priority:2"`
	// 首次建立关系时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
	// 更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
	// 删除时间，毫秒；0:有效好友
	DeletedTs uint64 `json:"deleted_ts" gorm:"column:deleted_ts;type:bigint unsigned;not null;default:0;index:idx_uid_friends,priority:2;index:idx_friend_owners,priority:2"`
}

func (Friend) TableName() string { return "friend" }
