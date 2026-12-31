package po

type FriendRequest struct {
	// 好友申请ID，雪花ID
	RequestId uint64 `json:"request_id,string" gorm:"column:request_id;type:bigint unsigned;primaryKey;not null;index:idx_received_requests,priority:5;index:idx_sent_requests,priority:5;index:idx_expiring_requests,priority:3"`
	// 申请人UID
	SenderUid uint64 `json:"sender_uid,string" gorm:"column:sender_uid;type:bigint unsigned;not null;uniqueIndex:uniq_pending_pair,priority:1;index:idx_sent_requests,priority:1"`
	// 接收人UID，不允许等于sender_uid
	ReceiverUid uint64 `json:"receiver_uid,string" gorm:"column:receiver_uid;type:bigint unsigned;not null;uniqueIndex:uniq_pending_pair,priority:2;index:idx_received_requests,priority:1"`
	// 申请说明
	RequestMsg string `json:"request_msg" gorm:"column:request_msg;type:varchar(255);not null;default:"`
	// 添加来源，与friend.source一致
	Source uint32 `json:"source" gorm:"column:source;type:tinyint unsigned;not null;default:0"`
	// 0:待处理 1:已同意 2:已拒绝 3:已撤销 4:已过期
	Status uint32 `json:"status" gorm:"column:status;type:tinyint unsigned;not null;default:0;index:idx_received_requests,priority:3;index:idx_sent_requests,priority:3;index:idx_expiring_requests,priority:1"`
	// 处理人UID；0:未处理或系统处理
	HandlerUid uint64 `json:"handler_uid,string" gorm:"column:handler_uid;type:bigint unsigned;not null;default:0"`
	// 处理说明
	HandleMsg string `json:"handle_msg" gorm:"column:handle_msg;type:varchar(255);not null;default:"`
	// 处理时间，毫秒；0:未处理
	HandledTs uint64 `json:"handled_ts" gorm:"column:handled_ts;type:bigint unsigned;not null;default:0"`
	// 申请到期时间，毫秒；0:不过期
	ExpiresTs uint64 `json:"expires_ts" gorm:"column:expires_ts;type:bigint unsigned;not null;default:0;index:idx_expiring_requests,priority:2"`
	// 申请时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0;index:idx_received_requests,priority:4;index:idx_sent_requests,priority:4"`
	// 更新时间，毫秒
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
	// 全局删除时间，毫秒；0:未删除，不用于单方隐藏申请
	DeletedTs uint64 `json:"deleted_ts" gorm:"column:deleted_ts;type:bigint unsigned;not null;default:0;index:idx_received_requests,priority:2;index:idx_sent_requests,priority:2"`
	// 待处理唯一标记；已处理为NULL，允许保留多次申请历史
	PendingFlag *uint32 `json:"pending_flag" gorm:"column:pending_flag;type:tinyint unsigned;uniqueIndex:uniq_pending_pair,priority:3;->"`
}

func (FriendRequest) TableName() string { return "friend_request" }
