package constant

const (
	// 目标资源不存在。
	FRIEND_RESULT_NOT_FOUND int32 = 3404
	// 无权限或策略不允许。
	FRIEND_RESULT_FORBIDDEN int32 = 3403
	// 状态冲突或已处理。
	FRIEND_RESULT_CONFLICT int32 = 3409
	// 业务参数无效。
	FRIEND_RESULT_INVALID int32 = 3422
	// 分页版本变化或增量游标失效，需重新同步。
	FRIEND_RESULT_SYNC_RESET int32 = 3410
)
