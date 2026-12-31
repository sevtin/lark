package cache

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// socialDeleteFallbackDelay 是预删时为补偿任务设置的兜底延迟。
	socialDeleteFallbackDelay = 30 * time.Second
	// socialDeleteDelay 是业务执行结束后再次删除缓存的延迟。
	socialDeleteDelay = time.Second
	// socialDeletePollInterval 是补偿工作协程检查到期删除任务的间隔。
	socialDeletePollInterval = 250 * time.Millisecond
	// socialDeleteAttemptTimeout 是每个缓存范围执行一次补偿删除的超时。
	socialDeleteAttemptTimeout = 2 * time.Second
	// socialDeleteBatchSize 限制单次脚本确认的到期删除任务数。
	socialDeleteBatchSize = 100
	// socialDeleteTicketBytes 是缓存删除补偿凭证所用的随机字节数。
	socialDeleteTicketBytes = 16
)

var invalidateSocialQuery = redis.NewScript(`
if ARGV[3]=='' then redis.call('DEL',KEYS[1]) else redis.call('HDEL',KEYS[1],ARGV[3]) end
redis.call('INCR',KEYS[2])
redis.call('ZADD',KEYS[3],ARGV[1],ARGV[2])
return 1`)
var finishSocialDelete = redis.NewScript(`
local jobs=redis.call('ZRANGEBYSCORE',KEYS[3],'-inf',ARGV[1],'LIMIT',0,ARGV[2])
if #jobs==0 then return 0 end
for _,ticket in ipairs(jobs) do
 local field=string.match(ticket,':(.+)$')
 if field then redis.call('HDEL',KEYS[1],field) else redis.call('DEL',KEYS[1]); break end
end
redis.call('INCR',KEYS[2])
redis.call('ZREM',KEYS[3],unpack(jobs))
return #jobs`)

func (c *socialQueryCache) Invalidate(ctx context.Context, scope string) (string, error) {
	return c.invalidate(ctx, scope, "")
}

// InvalidateField 仅删除该查询字段，凭证携带相同字段供延迟删除和重启补偿使用。
func (c *socialQueryCache) InvalidateField(ctx context.Context, scope string, key string) (string, error) {
	return c.invalidate(ctx, scope, socialField(key))
}

func (c *socialQueryCache) invalidate(ctx context.Context, scope string, field string) (string, error) {
	c.scopes.Store(scope, struct{}{})
	var bytes [socialDeleteTicketBytes]byte
	if _, err := io.ReadFull(c.ticketRandom, bytes[:]); err != nil {
		return "", fmt.Errorf("generate social delete ticket: %w", err)
	}
	ticket := hex.EncodeToString(bytes[:])
	if field != "" {
		ticket += ":" + field
	}
	// Persist the compensation before touching MySQL. A crashed writer leaves a job for the worker.
	if err := invalidateSocialQuery.Run(ctx, c.client.Raw(), c.keys(scope), c.nowMillis()+socialDeleteFallbackDelay.Milliseconds(), ticket, field).Err(); err != nil {
		return "", fmt.Errorf("invalidate before social write: %w", err)
	}
	return ticket, nil
}
func (c *socialQueryCache) ScheduleDelete(ctx context.Context, scope string, ticket string) error {
	if err := c.client.Raw().ZAdd(ctx, c.keys(scope)[2], redis.Z{Score: float64(c.nowMillis() + socialDeleteDelay.Milliseconds()), Member: ticket}).Err(); err != nil {
		return fmt.Errorf("schedule delayed social delete: %w", err)
	}
	return nil
}
func (c *socialQueryCache) RunDeletes(ctx context.Context) {
	ticker := time.NewTicker(socialDeletePollInterval)
	defer ticker.Stop()
	// Fixed scopes also recover persisted jobs after a process restart.
	for _, scope := range []string{"friend", "group", SenderDisplayScope} {
		c.scopes.Store(scope, struct{}{})
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		c.scopes.Range(func(scope any, _ any) bool {
			attempt, cancel := context.WithTimeout(ctx, socialDeleteAttemptTimeout)
			// Failed deletions leave their durable queue entries in place for the next attempt.
			_ = finishSocialDelete.Run(attempt, c.client.Raw(), c.keys(scope.(string)), c.nowMillis(), socialDeleteBatchSize).Err()
			cancel()
			return ctx.Err() == nil
		})
	}
}
