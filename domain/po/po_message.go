package po

type Message struct {
	// 会话ID，统一关联conversation.conv_id
	ConvId uint64 `json:"conv_id" gorm:"column:conv_id;type:bigint unsigned;primaryKey;not null;index:idx_scope_history,priority:1;index:idx_public_history,priority:1"`
	// 会话类型快照，与conversation.conv_type一致；0:未确定 1:私聊 2:群聊 3:广播频道；其他类型由会话服务定义
	ConvType uint32 `json:"conv_type" gorm:"column:conv_type;type:tinyint unsigned;not null;default:0"`
	// 会话内单调递增SEQ；从1开始，允许空洞，永不复用
	MsgSeq uint64 `json:"msg_seq" gorm:"column:msg_seq;type:bigint unsigned;primaryKey;not null;index:idx_scope_history,priority:5;index:idx_public_history,priority:4"`
	// 服务端雪花消息ID
	SrvMsgId uint64 `json:"srv_msg_id" gorm:"column:srv_msg_id;type:bigint unsigned;not null;uniqueIndex:uniq_srv_msg_id,priority:1"`
	// 客户端UUID幂等号，跨设备唯一且重试不变；系统消息可为NULL
	CliMsgId *string `json:"cli_msg_id" gorm:"column:cli_msg_id;type:char(36)"`
	// 本会话线程根消息SEQ；0:无
	RootSeq uint64 `json:"root_seq" gorm:"column:root_seq;type:bigint unsigned;not null;default:0"`
	// 本会话回复目标SEQ；0:无；读取目标须重新鉴权
	ReplySeq uint64 `json:"reply_seq" gorm:"column:reply_seq;type:bigint unsigned;not null;default:0"`
	// 逐条转发的源srv_msg_id；0:原生消息或合并卡片；非0禁止再次转发
	ForwardParentId uint64 `json:"forward_parent_id" gorm:"column:forward_parent_id;type:bigint unsigned;not null;default:0"`
	// 发送者UID；0:系统
	SenderUid uint64 `json:"sender_uid" gorm:"column:sender_uid;type:bigint unsigned;not null"`
	// 私聊接收人UID；群聊/频道为0
	ReceiverUid uint64 `json:"receiver_uid,string" gorm:"column:receiver_uid;type:bigint unsigned;not null;default:0"`
	// 发送平台，仅作来源信息，不参与幂等键
	SenderPlatform uint32 `json:"sender_platform" gorm:"column:sender_platform;type:tinyint unsigned;not null;default:0"`
	// 发送时昵称快照，支持utf8mb4
	SenderName string `json:"sender_name" gorm:"column:sender_name;type:varchar(64);not null;default:"`
	// 发送时头像快照
	SenderAvatar string `json:"sender_avatar" gorm:"column:sender_avatar;type:varchar(160);not null;default:"`
	// 消息来源；0:未指定 1:用户消息 2:系统消息
	Source uint32 `json:"source" gorm:"column:source;type:int unsigned;not null;default:0"`
	// 消息类型；未读策略由消息服务代码定义，发送时保存unread_mode快照
	MsgType uint32 `json:"msg_type" gorm:"column:msg_type;type:int unsigned;not null"`
	// 消息正文/结构化载荷；附件存对象存储，本列仅保存引用
	Body string `json:"body" gorm:"column:body;type:mediumtext;not null"`
	// 0:全体有权查看的会话成员 1:仅指定用户白名单
	VisibilityScope uint32 `json:"visibility_scope" gorm:"column:visibility_scope;type:tinyint unsigned;not null;default:0;index:idx_scope_history,priority:2;index:idx_public_history,priority:2"`
	// 发送时快照类型策略：0:NONE 1:ALL_VISIBLE 2:SELECTED_VISIBLE，不追溯配置变更
	UnreadMode uint32 `json:"unread_mode" gorm:"column:unread_mode;type:tinyint unsigned;not null"`
	// 0:正常 1:撤回；撤回后不可读取正文且不计未读
	Status uint32 `json:"status" gorm:"column:status;type:tinyint unsigned;not null;default:0;index:idx_scope_history,priority:3"`
	// 客户端发送时间，毫秒，不作为排序或授权依据
	SentTs uint64 `json:"sent_ts" gorm:"column:sent_ts;type:bigint unsigned;not null;default:0"`
	// 服务端消息时间，毫秒；会话内以SEQ排序
	SrvTs uint64 `json:"srv_ts" gorm:"column:srv_ts;type:bigint unsigned;not null"`
	// 引用序号；0:无；msg_type=100:撤回原消息SEQ；101:群清空截止SEQ
	RefSeq uint64 `json:"ref_seq" gorm:"column:ref_seq;type:bigint unsigned;not null;default:0"`
	// 该消息最近变更的事件版本，客户端按此去重/防旧版本覆盖
	ChangeSeq uint64 `json:"change_seq" gorm:"column:change_seq;type:bigint unsigned;not null;default:0"`
	// 编辑/撤回时间，毫秒，仅作展示，不用作同步游标
	UpdatedTs uint64 `json:"updated_ts" gorm:"column:updated_ts;type:bigint unsigned;not null;default:0"`
	// 全局逻辑删除时间，毫秒；0:未删除
	DeletedTs uint64 `json:"deleted_ts" gorm:"column:deleted_ts;type:bigint unsigned;not null;default:0;index:idx_scope_history,priority:4;index:idx_public_history,priority:3"`
}

func (Message) TableName() string { return "message" }
