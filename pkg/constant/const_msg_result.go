package constant

const (
	MSG_RESULT_SYNC_INVALID      int32 = 2410 // 消息同步凭证无效或已过期
	MSG_RESULT_ACCESS_CHANGED    int32 = 2411 // 历史读取权限已变化，需重新初始化
	MSG_RESULT_EPOCH_CHANGED     int32 = 2412 // 服务端业务数据代次不匹配
	MSG_RESULT_NOT_FOUND         int32 = 2404 // 消息或会话不存在
	MSG_RESULT_CONFLICT          int32 = 2409 // 幂等请求载荷冲突或消息版本冲突
	MSG_RESULT_INVALID_ARGUMENT  int32 = 2702 // 消息正文或操作参数不合法
	MSG_RESULT_PERMISSION_DENIED int32 = 2703 // 无会话或消息操作权限
)
