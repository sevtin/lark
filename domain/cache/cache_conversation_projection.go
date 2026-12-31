package cache

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"time"

	"github.com/bytedance/sonic"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"

	"lark/pkg/common/xredis"
)

const (
	conversationProjectionTTL         = 2 * time.Minute
	conversationProjectionLoadTimeout = 5 * time.Second
)

// A projection contains only preview pointers. SQL versions and live membership authorize its use.
type ConversationProjection struct {
	Version  string `json:"version"`
	LastSeq  uint64 `json:"last_seq"`
	LastTime uint64 `json:"last_time"`
}
type ConversationProjectionKey struct {
	ConvID  uint64
	Version string
}
type ConversationProjectionCache interface {
	ReadBatch(ctx context.Context, uid int64, keys []ConversationProjectionKey) (map[uint64]*ConversationProjection, error)
	LoadBatch(ctx context.Context, uid int64, keys []ConversationProjectionKey, loader func(ctx context.Context, missing []ConversationProjectionKey) (map[uint64]*ConversationProjection, error)) (map[uint64]*ConversationProjection, error)
}
type conversationProjectionCache struct {
	client *xredis.Client
	flight singleflight.Group
}

func NewConversationProjectionCache(client *xredis.Client) ConversationProjectionCache {
	return &conversationProjectionCache{client: client}
}
func (c *conversationProjectionCache) key(uid int64, id uint64) string {
	return c.client.RealKey(fmt.Sprintf("conversation:projection:v1:%d:%d", uid, id))
}
func (c *conversationProjectionCache) ReadBatch(ctx context.Context, uid int64, keys []ConversationProjectionKey) (map[uint64]*ConversationProjection, error) {
	out := make(map[uint64]*ConversationProjection, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	pipe := c.client.Raw().Pipeline()
	commands := make([]*redis.StringCmd, len(keys))
	for i, key := range keys {
		commands[i] = pipe.Get(ctx, c.key(uid, key.ConvID))
	}
	if _, err := pipe.Exec(ctx); err != nil && err != redis.Nil {
		return nil, fmt.Errorf("read conversation projections: %w", err)
	}
	for i, command := range commands {
		raw, err := command.Bytes()
		if err == redis.Nil {
			continue
		}
		if err != nil {
			return nil, err
		}
		value := new(ConversationProjection)
		if sonic.Unmarshal(raw, value) == nil && value.Version == keys[i].Version {
			out[keys[i].ConvID] = value
		}
	}
	return out, nil
}

// LoadBatch coalesces an ordered versioned batch. Validation inside loader must finish
// before any value is published; canceling one waiter does not abort shared work.
func (c *conversationProjectionCache) LoadBatch(ctx context.Context, uid int64, keys []ConversationProjectionKey, loader func(ctx context.Context, missing []ConversationProjectionKey) (map[uint64]*ConversationProjection, error)) (map[uint64]*ConversationProjection, error) {
	if len(keys) == 0 {
		return map[uint64]*ConversationProjection{}, nil
	}
	keys = slices.Clone(keys)
	encoded, err := sonic.Marshal(keys)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(encoded)
	result := c.flight.DoChan(fmt.Sprintf("%d:%x", uid, hash), func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), conversationProjectionLoadTimeout)
		defer cancel()
		values, err := c.ReadBatch(loadCtx, uid, keys)
		if err != nil {
			return nil, err
		}
		missing := make([]ConversationProjectionKey, 0, len(keys))
		for _, key := range keys {
			if values[key.ConvID] == nil {
				missing = append(missing, key)
			}
		}
		if len(missing) > 0 {
			loaded, err := loader(loadCtx, missing)
			if err != nil {
				return nil, err
			}
			pipe := c.client.Raw().Pipeline()
			for _, key := range missing {
				value := loaded[key.ConvID]
				if value == nil || value.Version != key.Version {
					return nil, fmt.Errorf("projection loader returned a different version for %d", key.ConvID)
				}
				raw, err := sonic.Marshal(value)
				if err != nil {
					return nil, err
				}
				pipe.Set(loadCtx, c.key(uid, key.ConvID), raw, conversationProjectionTTL)
				values[key.ConvID] = value
			}
			if _, err := pipe.Exec(loadCtx); err != nil {
				return nil, fmt.Errorf("publish conversation projections: %w", err)
			}
		}
		return sonic.Marshal(values)
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case loaded := <-result:
		if loaded.Err != nil {
			return nil, loaded.Err
		}
		var values map[uint64]*ConversationProjection
		if err := sonic.Unmarshal(loaded.Val.([]byte), &values); err != nil {
			return nil, fmt.Errorf("decode coalesced projections: %w", err)
		}
		return values, nil
	}
}
