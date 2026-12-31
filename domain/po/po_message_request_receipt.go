package po

import "time"

type MessageRequestReceipt struct {
	// 命令终态结果码；0为持久成功，不包含消息正文。
	ResultCode int32 `json:"result_code" gorm:"column:result_code;type:int;not null;default:0"`
	// 持久业务拒绝说明。
	ResultMsg string `json:"result_msg" gorm:"column:result_msg;type:varchar(512);not null;default:"`
	// 操作关联的消息SEQ或实际已读位置。
	MsgSeq uint64 `json:"msg_seq" gorm:"column:msg_seq;type:bigint unsigned;not null;default:0"`
	// 新建消息的服务端ID；非新建操作可为0。
	SrvMsgId uint64 `json:"srv_msg_id" gorm:"column:srv_msg_id;type:bigint unsigned;not null;default:0"`
	// 发送者UID
	SenderUid uint64 `json:"sender_uid" gorm:"column:sender_uid;type:bigint unsigned;primaryKey;not null"`
	// 操作名称
	Operation string `json:"operation" gorm:"column:operation;type:varchar(16);primaryKey;not null"`
	// 请求幂等UUID
	RequestUuid string `json:"request_uuid" gorm:"column:request_uuid;type:char(36);primaryKey;not null"`
	// 会话ID
	ConvId uint64 `json:"conv_id" gorm:"column:conv_id;type:bigint unsigned;not null"`
	// 规范请求摘要
	RequestHash string `json:"request_hash" gorm:"column:request_hash;type:char(64);not null"`
	// 回执创建时间；旧回执迁移时为迁移时间，不推测原请求时间
	CreatedAt time.Time `json:"created_at" gorm:"column:created_at;type:timestamp(3);not null;default:CURRENT_TIMESTAMP(3)"`
	// 允许清理的最早Unix毫秒时间；0:本数据代次内永久保留；不得自动给旧回执设置过期时间
	ExpiresTs uint64 `json:"expires_ts" gorm:"column:expires_ts;type:bigint unsigned;not null;default:0;index:idx_receipt_expiry,priority:1"`
}

func (MessageRequestReceipt) TableName() string { return "message_request_receipt" }
