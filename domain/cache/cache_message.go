package cache

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bytedance/sonic"
	"github.com/dgraph-io/ristretto/v2"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
	"google.golang.org/protobuf/proto"

	"lark/domain/repo"
	"lark/pkg/common/xredis"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_msg"
)

const (
	// messageBodyTTL 是消息正文缓存的保留时间。
	messageBodyTTL          = 10 * time.Minute
	messageBodyRedisTimeout = 100 * time.Millisecond
	messageBodyLoadTimeout  = 5 * time.Second
)

var replaceMessageBody = redis.NewScript(`
 if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
 redis.call('SET', KEYS[1], ARGV[2], 'EX', ARGV[3])
 return 1
`)

type MessageCache interface {
	Close()
	GetBatch(ctx context.Context, epoch string, convID uint64, metadata []*dto.ListMessage) (map[uint64]*pb.Message, error)
	Get(ctx context.Context, convID uint64, msgSeq uint64) (*pb.Message, error)
	Delete(ctx context.Context, convID uint64, msgSeq uint64) error
}
type messageCache struct {
	client   *xredis.Client
	messages repo.MessageRepository
	flight   singleflight.Group
	memoryMu sync.RWMutex
	closed   bool
	memory   *ristretto.Cache[string, []byte]
}

func NewMessageCache(client *xredis.Client, messages repo.MessageRepository) (MessageCache, error) {
	memory, err := ristretto.NewCache(&ristretto.Config[string, []byte]{NumCounters: 1_000_000, MaxCost: 512 << 20, BufferItems: 64})
	if err != nil {
		return nil, fmt.Errorf("create message body memory cache: %w", err)
	}
	return &messageCache{client: client, messages: messages, memory: memory}, nil
}
func (c *messageCache) Close() {
	c.memoryMu.Lock()
	defer c.memoryMu.Unlock()
	if !c.closed {
		c.closed = true
		c.memory.Close()
	}
}

func (c *messageCache) cachedBody(key string) ([]byte, bool) {
	c.memoryMu.RLock()
	defer c.memoryMu.RUnlock()
	if c.closed {
		return nil, false
	}
	return c.memory.Get(key)
}
func (c *messageCache) rememberBody(key string, raw []byte) {
	c.memoryMu.RLock()
	defer c.memoryMu.RUnlock()
	if c.closed {
		return
	}
	c.memory.SetWithTTL(key, raw, int64(len(key)+len(raw)+64), messageBodyTTL)
}
func (c *messageCache) key(convID uint64, msgSeq uint64) string {
	return c.client.RealKey(fmt.Sprintf("message:%d:%d", convID, msgSeq))
}
func (c *messageCache) Get(ctx context.Context, convID uint64, msgSeq uint64) (*pb.Message, error) {
	// Always verify the authoritative state/version before using a cached body.
	state, err := c.messages.State(ctx, convID, msgSeq)
	if err != nil {
		return nil, err
	}
	if state.Status != pb.MsgStatus_MSG_STATUS_NORMAL {
		return state, nil
	}
	key := c.key(convID, msgSeq)
	cached, cacheErr := c.client.Raw().Get(ctx, key).Result()
	if cacheErr == nil {
		m := new(pb.Message)
		if sonic.UnmarshalString(cached, m) == nil &&
			m.ConvId == convID && m.MsgSeq == msgSeq &&
			m.ChangeSeq == state.ChangeSeq && m.Status == state.Status &&
			m.VisibilityScope == state.VisibilityScope {
			return m, nil
		}
	}
	// A caller that observed a newer version must not join a slow load of the old body.
	flightKey := key + ":" + strconv.FormatUint(state.ChangeSeq, 10)
	result := c.flight.DoChan(flightKey, func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), messageBodyLoadTimeout)
		defer cancel()
		m, err := c.messages.Get(loadCtx, convID, msgSeq)
		if err != nil {
			return nil, err
		}
		raw, err := sonic.MarshalString(m)
		if err != nil {
			return nil, err
		}
		// Publish only over the cache state observed before loading. A slower
		// load must not overwrite a body filled by another request.
		switch cacheErr {
		case redis.Nil:
			_ = c.client.Raw().SetNX(loadCtx, key, raw, messageBodyTTL).Err()
		case nil:
			_ = replaceMessageBody.Run(loadCtx, c.client.Raw(), []string{key}, cached, raw, int64(messageBodyTTL/time.Second)).Err()
		}
		return m, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case loaded := <-result:
		if loaded.Err != nil {
			return nil, loaded.Err
		}
		return proto.Clone(loaded.Val.(*pb.Message)).(*pb.Message), nil
	}
}
func (c *messageCache) Delete(ctx context.Context, convID uint64, msgSeq uint64) error {
	return c.client.Raw().Del(ctx, c.key(convID, msgSeq)).Err()
}

// GetBatch reads only already-filtered positions. Current SQL metadata (or a
// SQL-version-validated window) remains authoritative for each body's version.
func (c *messageCache) GetBatch(ctx context.Context, epoch string, convID uint64, metadata []*dto.ListMessage) (map[uint64]*pb.Message, error) {
	out := make(map[uint64]*pb.Message, len(metadata))
	if len(metadata) == 0 {
		return out, nil
	}
	cacheKey := c.client.RealKey(fmt.Sprintf("history:body:v3:{%s:%d}", epoch, convID))
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fields := make([]string, 0, len(metadata))
	remote := make([]*dto.ListMessage, 0, len(metadata))
	for _, row := range metadata {
		field := strconv.FormatUint(row.MsgSeq, 10)
		key := cacheKey + ":" + field
		var m pb.Message
		if raw, ok := c.cachedBody(key); ok && proto.Unmarshal(raw, &m) == nil && matchesMetadata(&m, convID, row) {
			out[row.MsgSeq] = &m
		} else {
			fields = append(fields, field)
			remote = append(remote, row)
		}
	}
	var values []any
	var cacheErr error
	if len(fields) > 0 {
		cacheCtx, cancel := context.WithTimeout(ctx, messageBodyRedisTimeout)
		values, cacheErr = c.client.Raw().HMGet(cacheCtx, cacheKey, fields...).Result()
		cancel()
	}
	missing := make([]uint64, 0, len(remote))
	var expected map[uint64]*dto.ListMessage
	var key strings.Builder
	for i, row := range remote {
		var m pb.Message
		var raw string
		if cacheErr == nil && i < len(values) {
			raw, _ = values[i].(string)
		}
		if raw != "" && proto.Unmarshal([]byte(raw), &m) == nil && matchesMetadata(&m, convID, row) {
			out[row.MsgSeq] = &m
			c.rememberBody(cacheKey+":"+fields[i], []byte(raw))
		} else {
			if expected == nil {
				expected = make(map[uint64]*dto.ListMessage, len(remote))
				fmt.Fprintf(&key, "history:%s:%d:", epoch, convID)
			}
			missing = append(missing, row.MsgSeq)
			expected[row.MsgSeq] = proto.Clone(row).(*dto.ListMessage)
			fmt.Fprintf(&key, "%d/%d,", row.MsgSeq, row.ChangeSeq)
		}
	}
	if len(missing) == 0 {
		return out, nil
	}
	result := c.flight.DoChan(key.String(), func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), messageBodyLoadTimeout)
		defer cancel()
		return c.loadHistoryBodies(loadCtx, cacheKey, convID, missing, expected)
	})
	var rows []*pb.Message
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case loaded := <-result:
		if loaded.Err != nil {
			return nil, loaded.Err
		}
		rows = loaded.Val.([]*pb.Message)
	}
	for _, m := range rows {
		row := expected[m.MsgSeq]
		if row != nil && matchesMetadata(m, convID, row) {
			out[m.MsgSeq] = proto.Clone(m).(*pb.Message)
		}
	}
	return out, nil
}

func (c *messageCache) loadHistoryBodies(ctx context.Context, cacheKey string, convID uint64, missing []uint64, expected map[uint64]*dto.ListMessage) ([]*pb.Message, error) {
	rows, err := c.messages.HistoryMessages(ctx, convID, missing)
	if err != nil {
		return nil, err
	}
	// HSETEX atomically applies a separate 10-minute TTL to every body being
	// written. Reading or filling another field does not extend older fields.
	args := []any{"HSETEX", cacheKey, "EX", int64(messageBodyTTL / time.Second), "FIELDS", 0}
	count := 0
	for _, m := range rows {
		row := expected[m.MsgSeq]
		if row == nil || !matchesMetadata(m, convID, row) {
			continue
		}
		raw, err := proto.Marshal(m)
		if err != nil {
			return nil, fmt.Errorf("encode history body: %w", err)
		}
		field := strconv.FormatUint(m.MsgSeq, 10)
		c.rememberBody(cacheKey+":"+field, raw)
		args = append(args, field, raw)
		count++
	}
	if count > 0 {
		args[5] = count
		writeCtx, writeCancel := context.WithTimeout(ctx, messageBodyRedisTimeout)
		// Redis remains optional; SQL execution errors are still propagated.
		_ = c.client.Raw().Do(writeCtx, args...).Err()
		writeCancel()
	}
	return rows, nil
}

func matchesMetadata(m *pb.Message, convID uint64, row *dto.ListMessage) bool {
	return m.ConvId == convID && m.MsgSeq == row.MsgSeq &&
		m.ChangeSeq == row.ChangeSeq && uint32(m.Status) == row.Status &&
		m.Status == pb.MsgStatus_MSG_STATUS_NORMAL &&
		m.VisibilityScope == row.VisibilityScope &&
		uint32(m.MsgType) == row.MsgType && m.RefSeq == row.RefSeq
}
