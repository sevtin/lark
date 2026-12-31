package constant

const (
	// 目标资源不存在。
	GROUP_RESULT_NOT_FOUND int32 = 4404
	// 无权限或策略不允许。
	GROUP_RESULT_FORBIDDEN int32 = 4403
	// 状态冲突或已处理。
	GROUP_RESULT_CONFLICT int32 = 4409
	// 分页版本变化或增量游标失效，需重新同步。
	GROUP_RESULT_SYNC_RESET int32 = 4410
)
