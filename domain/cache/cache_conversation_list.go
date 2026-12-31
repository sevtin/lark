package cache

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strconv"
	"time"

	"golang.org/x/sync/singleflight"
	"google.golang.org/protobuf/proto"

	"lark/pkg/common/xredis"
	pb "lark/pkg/proto/pb_conversation"
)

const (
	// conversationListEntryTTL 是单个会话详情缓存字段的保留时间。
	conversationListEntryTTL    = 2 * time.Minute
	conversationListLoadTimeout = 5 * time.Second
)

// ConversationListCache stores derived details, never membership decisions.
// Callers must obtain current SQL source versions before ReadBatch.
type ConversationListCache interface {
	Coalesce(ctx context.Context, uid int64, ids []uint64, loader func(ctx context.Context) ([]*pb.ConversationItem, error)) ([]*pb.ConversationItem, error)
	ReadBatch(ctx context.Context, uid int64, keys []ConversationProjectionKey) (map[uint64]*pb.ConversationItem, error)
	WriteBatch(ctx context.Context, uid int64, keys []ConversationProjectionKey, items []*pb.ConversationItem) error
}

type conversationListCache struct {
	client *xredis.Client
	flight singleflight.Group
}

func NewConversationListCache(client *xredis.Client) ConversationListCache {
	return &conversationListCache{client: client}
}

func (c *conversationListCache) key(uid int64) string {
	return c.client.RealKey(fmt.Sprintf("conversation:list:v6:{%d}", uid))
}

// Only overlapping requests share work: there is no time-based authorization cache.
// The request order is part of the key, including absent IDs in the result slice.
func (c *conversationListCache) Coalesce(ctx context.Context, uid int64, ids []uint64, loader func(ctx context.Context) ([]*pb.ConversationItem, error)) ([]*pb.ConversationItem, error) {
	hash := sha256.New()
	var value [8]byte
	for _, id := range ids {
		binary.LittleEndian.PutUint64(value[:], id)
		hash.Write(value[:])
	}
	key := fmt.Sprintf("%d:%x", uid, hash.Sum(nil))
	result := c.flight.DoChan(key, func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), conversationListLoadTimeout)
		defer cancel()
		items, err := loader(loadCtx)
		if err != nil {
			return nil, err
		}
		batch := &pb.ConversationListCacheBatch{Slots: make([]*pb.ConversationListCacheSlot, len(items))}
		for i, item := range items {
			batch.Slots[i] = &pb.ConversationListCacheSlot{Item: item}
		}
		return proto.Marshal(batch)
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case loaded := <-result:
		if loaded.Err != nil {
			return nil, loaded.Err
		}
		// Each RPC owns its protobuf objects; gRPC marshaling cannot race with callers.
		var batch pb.ConversationListCacheBatch
		if err := proto.Unmarshal(loaded.Val.([]byte), &batch); err != nil {
			return nil, fmt.Errorf("decode coalesced conversation list: %w", err)
		}
		items := make([]*pb.ConversationItem, len(batch.Slots))
		for i, slot := range batch.Slots {
			items[i] = slot.GetItem()
		}
		return items, nil
	}
}

func (c *conversationListCache) ReadBatch(ctx context.Context, uid int64, keys []ConversationProjectionKey) (map[uint64]*pb.ConversationItem, error) {
	out := make(map[uint64]*pb.ConversationItem, len(keys))
	if len(keys) == 0 {
		return out, nil
	}

	fields := make([]string, len(keys))
	for i, key := range keys {
		fields[i] = strconv.FormatUint(key.ConvID, 10)
	}
	values, err := c.client.Raw().HMGet(ctx, c.key(uid), fields...).Result()
	if err != nil {
		return nil, fmt.Errorf("read conversation list details: %w", err)
	}
	for i, value := range values {
		raw, ok := value.(string)
		if !ok {
			continue
		}
		var entry pb.ConversationListCacheEntry
		if proto.Unmarshal([]byte(raw), &entry) == nil && entry.Version == keys[i].Version && entry.Item != nil && entry.Item.Conversation != nil && entry.Item.Conversation.ConvId == keys[i].ConvID {
			out[keys[i].ConvID] = entry.Item
		}
	}
	return out, nil
}

func (c *conversationListCache) WriteBatch(ctx context.Context, uid int64, keys []ConversationProjectionKey, items []*pb.ConversationItem) error {
	if len(keys) != len(items) {
		return fmt.Errorf("conversation list cache key/item count mismatch")
	}
	if len(keys) == 0 {
		return nil
	}

	args := []any{"HSETEX", c.key(uid), "EX", int64(conversationListEntryTTL / time.Second), "FIELDS", len(keys)}
	for i, key := range keys {
		if items[i] == nil || items[i].Conversation == nil || items[i].Conversation.ConvId != key.ConvID {
			return fmt.Errorf("conversation list cache key/item identity mismatch")
		}
		raw, err := proto.Marshal(&pb.ConversationListCacheEntry{Version: key.Version, Item: items[i]})
		if err != nil {
			return fmt.Errorf("encode conversation list detail: %w", err)
		}
		args = append(args, strconv.FormatUint(key.ConvID, 10), raw)
	}
	if err := c.client.Raw().Do(ctx, args...).Err(); err != nil {
		return fmt.Errorf("publish conversation list details: %w", err)
	}
	return nil
}
