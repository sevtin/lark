package po

type MessageReadState struct {
	// 会话ID
	ConvId uint64 `json:"conv_id" gorm:"column:conv_id;type:bigint unsigned;primaryKey;not null;index:idx_user_state_versions,priority:2;index:idx_read_position,priority:1"`
	// 用户UID，覆盖本人消息状态版本查询索引
	Uid uint64 `json:"uid" gorm:"column:uid;type:bigint unsigned;primaryKey;not null;index:idx_user_state_versions,priority:1"`
	// 已读扫描水位
	ReadSeq uint64 `json:"read_seq" gorm:"column:read_seq;index:idx_read_position,priority:2;type:bigint unsigned;not null;default:0"`
	// 个人消息状态版本；已读和个人删除同事务递增
	StateVer uint64 `json:"state_ver" gorm:"column:state_ver;type:bigint unsigned;not null;default:0;index:idx_user_state_versions,priority:3"`
	// 本人是否存在个人删除记录，供排序判断是否需要验证摘要
	HasDeletes bool `json:"has_deletes" gorm:"column:has_deletes;type:tinyint unsigned;not null;default:0"`
	// 成员存储基线；公共撤回后可能高于当前共享总数，下一次已读推进时重新计算
	MsgCount int64 `json:"msg_count" gorm:"column:msg_count;type:bigint;not null;default:0"`
	// 个人定向预览消息SEQ，0表示无摘要
	PreviewMsgSeq uint64 `json:"preview_msg_seq" gorm:"column:preview_msg_seq;type:bigint unsigned;not null;default:0"`
	// 个人定向预览原始可见位置，撤回时保持不变
	PreviewVisibleFromSeq uint64 `json:"preview_visible_from_seq" gorm:"column:preview_visible_from_seq;type:bigint unsigned;not null;default:0"`
	// 个人定向预览服务端时间（Unix毫秒）
	PreviewSrvTs uint64 `json:"preview_srv_ts" gorm:"column:preview_srv_ts;type:bigint unsigned;not null;default:0"`
}

func (MessageReadState) TableName() string { return "message_read_state" }
