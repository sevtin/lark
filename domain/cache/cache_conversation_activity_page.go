package cache

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"
	"time"

	"github.com/bytedance/sonic"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"

	"lark/pkg/common/xredis"
)

const (
	activityPageTTL         = 3 * time.Second
	activityPageLoadTimeout = 15 * time.Second
)

// ActivityPage 只保存排序后的 ID 与游标。读取详情时仍须实时核验归属和可见性。
type ActivityPage struct {
	IDs          []uint64 `json:"ids"`
	NextCursor   string   `json:"next_cursor"`
	HasMore      bool     `json:"has_more"`
	LatestCursor string   `json:"latest_cursor,omitempty"`
}

type ConversationActivityPageCache interface {
	LoadOrBuild(ctx context.Context, uid int64, cursor string, limit int, loader func(context.Context) (*ActivityPage, error)) (*ActivityPage, error)
}

type conversationActivityPageCache struct {
	client *xredis.Client
	flight singleflight.Group
}

func NewConversationActivityPageCache(client *xredis.Client) ConversationActivityPageCache {
	return &conversationActivityPageCache{client: client}
}

func (c *conversationActivityPageCache) key(uid int64, cursor string, limit int) string {
	sum := sha256.Sum256([]byte(cursor + ":" + strconv.Itoa(limit)))
	return c.client.RealKey(fmt.Sprintf("conversation:activity_page:v2:%d:%x", uid, sum))
}

func (c *conversationActivityPageCache) LoadOrBuild(ctx context.Context, uid int64, cursor string, limit int, loader func(context.Context) (*ActivityPage, error)) (*ActivityPage, error) {
	key := c.key(uid, cursor, limit)
	result := c.flight.DoChan(key, func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), activityPageLoadTimeout)
		defer cancel()
		raw, err := c.client.Raw().Get(loadCtx, key).Bytes()
		if err != nil && err != redis.Nil {
			return nil, fmt.Errorf("read conversation activity page: %w", err)
		}
		if err == nil {
			var page ActivityPage
			if sonic.Unmarshal(raw, &page) == nil && page.NextCursor != "" && len(page.IDs) <= limit {
				return raw, nil
			}
		}
		page, err := loader(loadCtx)
		if err != nil {
			return nil, err
		}
		if page == nil || page.NextCursor == "" || len(page.IDs) > limit {
			return nil, fmt.Errorf("invalid conversation activity page")
		}
		raw, err = sonic.Marshal(page)
		if err != nil {
			return nil, fmt.Errorf("encode conversation activity page: %w", err)
		}
		if err := c.client.Raw().Set(loadCtx, key, raw, activityPageTTL).Err(); err != nil {
			return nil, fmt.Errorf("publish conversation activity page: %w", err)
		}
		return raw, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case loaded := <-result:
		if loaded.Err != nil {
			return nil, loaded.Err
		}
		var page ActivityPage
		if err := sonic.Unmarshal(loaded.Val.([]byte), &page); err != nil {
			return nil, fmt.Errorf("decode conversation activity page: %w", err)
		}
		return &page, nil
	}
}
