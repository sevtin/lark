package socialcache

import (
	"context"
	"time"

	"lark/domain/cache"
	"lark/pkg/common/xlog"
)

const scheduleDeleteTimeout = 3 * time.Second

// ScheduleDelete 在写操作结束时独立安排二次删除。请求取消或事务回滚也需执行，
// 调度失败时保留预删阶段写入的补偿任务，不改变业务结果。
func ScheduleDelete(queries cache.SocialQueryCache, scope string, ticket string) {
	ctx, cancel := context.WithTimeout(context.Background(), scheduleDeleteTimeout)
	defer cancel()
	if err := queries.ScheduleDelete(ctx, scope, ticket); err != nil {
		xlog.Errorf("schedule %s delayed cache delete: %v", scope, err)
	}
}
