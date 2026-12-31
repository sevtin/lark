package cache

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/bytedance/sonic"
	"github.com/dgraph-io/ristretto/v2"
	"github.com/redis/go-redis/v9"

	"golang.org/x/sync/singleflight"

	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/common/xredis"
	dto "lark/pkg/proto/dto_msg"
)

const (
	// historyWindowTTL 是近期历史窗口缓存的保留时间。
	historyWindowTTL          = 10 * time.Minute
	historyWindowRedisTimeout = 100 * time.Millisecond
	historyWindowLoadTimeout  = 5 * time.Second
)

// historyWindowSize 是近期历史窗口保留的元数据数，含一条续页探针。
const historyWindowSize = 201

// HistoryCandidates contains shared metadata, never a user's permission decision.
// More proves there is at least one further candidate beyond this returned slice.
type HistoryCandidates struct {
	Epoch string
	Items []*dto.ListMessage
	More  bool
}
type HistoryWindowCache interface {
	Close()
	Page(ctx context.Context, position query.HistoryPosition, cursor uint64, lower uint64, forward bool, limit int) (*HistoryCandidates, error)
}
type historyWindowCache struct {
	client    *xredis.Client
	messages  repo.MessageRepository
	positions query.HistoryPositionQuery
	flight    singleflight.Group
	memoryMu  sync.RWMutex
	closed    bool
	memory    *ristretto.Cache[string, *historyWindow]
}
type historyWindow struct {
	Version  string
	Items    []*dto.ListMessage
	Complete bool
	Count    int
}

// Only a same/newer committed version may replace the window; epoch is part of the key.
var saveHistoryWindow = redis.NewScript(`
local previous = redis.call('GET', KEYS[1])
if previous then
    local ok, value = pcall(cjson.decode, previous)
    if ok and type(value) == 'table' and type(value.Version) == 'string' and value.Version > ARGV[1] then
        return 0
    end
end
redis.call('SET', KEYS[1], ARGV[2], 'EX', ARGV[3])
return 1
`)

func NewHistoryWindowCache(client *xredis.Client, messages repo.MessageRepository, positions query.HistoryPositionQuery) (HistoryWindowCache, error) {
	memory, err := ristretto.NewCache(&ristretto.Config[string, *historyWindow]{
		NumCounters: 200_000,
		MaxCost:     256 << 20,
		BufferItems: 64,
	})
	if err != nil {
		return nil, fmt.Errorf("create history metadata memory cache: %w", err)
	}
	return &historyWindowCache{client: client, messages: messages, positions: positions, memory: memory}, nil
}

func (c *historyWindowCache) Close() {
	c.memoryMu.Lock()
	defer c.memoryMu.Unlock()
	if !c.closed {
		c.closed = true
		c.memory.Close()
	}
}

func (c *historyWindowCache) localWindow(key string) (*historyWindow, bool) {
	c.memoryMu.RLock()
	defer c.memoryMu.RUnlock()
	if c.closed {
		return nil, false
	}
	return c.memory.Get(key)
}

func (c *historyWindowCache) remember(key string, window *historyWindow) {
	c.memoryMu.RLock()
	defer c.memoryMu.RUnlock()
	if c.closed {
		return
	}
	// Conservative per-record accounting covers the projection, pointer and map overhead.
	cost := int64(len(key) + len(window.Version) + 256*len(window.Items) + 256)
	c.memory.SetWithTTL(key, window, cost, historyWindowTTL)
}

func (c *historyWindowCache) Page(ctx context.Context, position query.HistoryPosition, cursor uint64, lower uint64, forward bool, limit int) (*HistoryCandidates, error) {
	if lower == ^uint64(0) || !forward && cursor > 0 && cursor <= lower {
		return &HistoryCandidates{}, nil
	}
	if forward {
		cursor = max(cursor, lower)
	}
	convID, epoch := position.ConvID, position.Epoch
	if convID == 0 || epoch == "" {
		return nil, fmt.Errorf("missing history window source position")
	}
	version := fmt.Sprintf("%020d:%020d", position.EventSeq, position.MsgSeq)
	key := c.client.RealKey(fmt.Sprintf("history:window:v1:%s:%d", epoch, convID))
	// SQL epoch/head validation precedes both cache tiers. Local metadata is
	// immutable; page() copies returned projections so callers own their objects.
	if cached, ok := c.localWindow(key); ok && cached.Version == version {
		if page, covered := cached.page(epoch, cursor, lower, forward, limit); covered {
			return page, nil
		}
	}
	var window historyWindow
	cacheCtx, cancel := context.WithTimeout(ctx, historyWindowRedisTimeout)
	raw, cacheErr := c.client.Raw().Get(cacheCtx, key).Bytes()
	cancel()
	if cacheErr == nil && sonic.Unmarshal(raw, &window) == nil && window.Version == version && validHistoryWindow(window, convID) {
		if page, ok := window.page(epoch, cursor, lower, forward, limit); ok {
			c.remember(key, &window)
			return page, nil
		}
	}
	// Deep history does not rebuild an unrelated recent window.
	if cursor > 0 || forward {
		return c.queryPage(ctx, epoch, convID, cursor, lower, forward, limit)
	}
	loaded := c.flight.DoChan(key+":"+version, func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), historyWindowLoadTimeout)
		defer cancel()
		// 倒序游标为排他上界，0 表示无上界。先限制范围，避免新消息占满整个窗口。
		var exclusiveUpper uint64
		if position.MsgSeq < math.MaxUint64 {
			exclusiveUpper = position.MsgSeq + 1
		}
		items, err := c.messages.HistoryMetadata(loadCtx, convID, exclusiveUpper, 0, false, historyWindowSize)
		if err != nil {
			return nil, err
		}
		w := historyWindow{Version: version, Items: items, Complete: len(items) < historyWindowSize, Count: len(items)}
		current, err := c.positions.Current(loadCtx, convID)
		if err != nil {
			return nil, err
		}
		stable := current == position
		if !stable {
			w.Version = ""
		}
		raw, err := sonic.Marshal(w)
		if err != nil {
			return nil, err
		}
		if stable {
			cacheCtx, cancel := context.WithTimeout(loadCtx, historyWindowRedisTimeout)
			_ = saveHistoryWindow.Run(cacheCtx, c.client.Raw(), []string{key}, version, raw, int64(historyWindowTTL/time.Second)).Err()
			cancel()
		}
		return raw, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-loaded:
		if result.Err != nil {
			return nil, result.Err
		}
		if err := sonic.Unmarshal(result.Val.([]byte), &window); err != nil {
			return nil, fmt.Errorf("decode history window: %w", err)
		}
		if window.Version == version {
			c.remember(key, &window)
		}
		page, _ := window.page(epoch, cursor, lower, forward, limit)
		return page, nil
	}
}
func validHistoryWindow(w historyWindow, convID uint64) bool {
	if len(w.Items) != w.Count || len(w.Items) > historyWindowSize || (!w.Complete && len(w.Items) != historyWindowSize) {
		return false
	}
	var previous uint64
	for i, row := range w.Items {
		if row == nil || row.ConvId != convID || row.MsgSeq == 0 || (i > 0 && row.MsgSeq >= previous) {
			return false
		}
		previous = row.MsgSeq
	}
	return true
}
