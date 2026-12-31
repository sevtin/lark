package constant

// Kafka业务topic集中声明；配置文件及部署脚本使用相同的实际名称。
const (
	// KafkaTopicMsg 接收msg校验后的普通消息及操作命令，由msg_store消费。
	KafkaTopicMsg = "CHAT_MSG"
	// KafkaTopicMsgFunding 接收wallet/red已提交资金事实，由msg_store现有消费组持久化通知。
	KafkaTopicMsgFunding = "CHAT_MSG_FUNDING"
	// KafkaTopicMsgStore 接收msg_store提交后的消息结果，由relay及会话活动投影消费。
	KafkaTopicMsgStore = "CHAT_MSG_STORE"
	// KafkaTopicRelay 接收relay展开接收范围后的聊天消息，由gateway消费。
	KafkaTopicRelay = "CHAT_RELAY"
	// KafkaTopicGroupMember 接收群成员异步批次，由group消费。
	KafkaTopicGroupMember = "CHAT_GROUP_MEMBER"
	// KafkaTopicEvent 接收业务事件及明确接收人名单，由relay消费。
	KafkaTopicEvent = "CHAT_EVENT"
	// KafkaTopicEventRelay 接收relay转交的业务事件，由gateway消费。
	KafkaTopicEventRelay = "CHAT_EVENT_RELAY"
	// KafkaTopicMsgForwardTask 接收批量转发任务，由msg消费并逐批校验权限。
	KafkaTopicMsgForwardTask = "CHAT_MSG_FORWARD_TASK"
	// KafkaTopicMsgBatchForward 接收已授权的转发批次，由msg_store批量写库。
	KafkaTopicMsgBatchForward = "CHAT_MSG_BATCH_FORWARD"
)
