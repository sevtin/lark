package cache

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"lark/pkg/common/xredis"
	"lark/pkg/utils"

	"github.com/bytedance/sonic"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
)

// SocialQueryCache caches user-facing query results. Permission checks remain authoritative.
// A scope is one service's data set; broad invalidation includes all pagination/filter variants.
type SocialQueryCache interface {
	Read(ctx context.Context, scope string, key string, result any, load func(ctx context.Context) (any, error)) error
	InvalidateField(ctx context.Context, scope string, key string) (string, error)
	Invalidate(ctx context.Context, scope string) (string, error)
	ScheduleDelete(ctx context.Context, scope string, ticket string) error
	RunDeletes(ctx context.Context)
}

const (
	// socialQueryTTL 是普通好友和群查询缓存的保留时间。
	socialQueryTTL = 30 * time.Second
	// socialQueryLoadTimeout 是多个请求共享一次缓存回源时的超时。
	socialQueryLoadTimeout = 10 * time.Second
)

type socialQueryCache struct {
	nowMillis    func() int64
	ticketRandom io.Reader
	client       *xredis.Client
	flight       singleflight.Group
	scopes       sync.Map
}

func NewSocialQueryCache(client *xredis.Client) SocialQueryCache {
	return &socialQueryCache{client: client, nowMillis: utils.NowMillis, ticketRandom: rand.Reader}
}
func (c *socialQueryCache) keys(scope string) []string {
	hash := sha256.Sum256([]byte(scope))
	prefix := c.client.RealKey("social:{" + hex.EncodeToString(hash[:]) + "}:")
	return []string{prefix + "data", prefix + "epoch", prefix + "pending"}
}

var publishSocialQuery = redis.NewScript(`
if (redis.call('GET',KEYS[2]) or '0')~=ARGV[1] then return 0 end
redis.call('HSET',KEYS[1],ARGV[2],ARGV[3])
redis.call('EXPIRE',KEYS[1],ARGV[4],'NX')
return 1`)

func socialField(key string) string {
	hash := sha256.Sum256([]byte(key))
	return hex.EncodeToString(hash[:])
}

func (c *socialQueryCache) Read(ctx context.Context, scope string, key string, result any, load func(ctx context.Context) (any, error)) error {
	keys := c.keys(scope)
	field := socialField(key)
	// Return serialized results so concurrent callers never share mutable protobuf objects.
	resultCh := c.flight.DoChan(keys[0]+":"+field, func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), socialQueryLoadTimeout)
		defer cancel()
		pipe := c.client.Raw().Pipeline()
		epochCmd := pipe.Get(loadCtx, keys[1])
		dataCmd := pipe.HGet(loadCtx, keys[0], field)
		if _, err := pipe.Exec(loadCtx); err != nil && !errors.Is(err, redis.Nil) {
			return nil, fmt.Errorf("read social query: %w", err)
		}
		epoch, err := epochCmd.Result()
		if errors.Is(err, redis.Nil) {
			epoch = "0"
		} else if err != nil {
			return nil, fmt.Errorf("read query cache epoch: %w", err)
		}
		raw, err := dataCmd.Bytes()
		if err == nil {
			return raw, nil
		}
		if !errors.Is(err, redis.Nil) {
			return nil, fmt.Errorf("read social query cache: %w", err)
		}
		data, err := load(loadCtx)
		if err != nil {
			return nil, err
		}
		raw, err = sonic.Marshal(data)
		if err != nil {
			return nil, fmt.Errorf("encode social query: %w", err)
		}
		// Business rejections are not cached; they can become valid after a state change.
		if response, ok := data.(interface{ GetCode() int32 }); !ok || response.GetCode() == 0 {
			if err := publishSocialQuery.Run(loadCtx, c.client.Raw(), keys[:2], epoch, field, string(raw), int64(socialQueryTTL/time.Second)).Err(); err != nil {
				return nil, fmt.Errorf("publish social query: %w", err)
			}
		}
		return raw, nil
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case loaded := <-resultCh:
		if loaded.Err != nil {
			return loaded.Err
		}
		if err := sonic.Unmarshal(loaded.Val.([]byte), result); err != nil {
			return fmt.Errorf("decode social query cache: %w", err)
		}
		return nil
	}
}
