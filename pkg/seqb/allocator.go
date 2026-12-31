// Package seqb 提供跨实例共享的分组序列号，内部负责 MySQL 预留和 Redis 发号。
package seqb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// Range 表示包含首尾的连续序列号区间，从 1 开始。
type Range struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
}

const (
	allocationTimeout = 10 * time.Second
	prefetchQueueSize = 1024
)

// Allocator 支持并发调用，fast 模式与其他实例共享 Redis 游标。
type Allocator struct {
	cfg       Config
	store     *store
	rdb       redis.UniversalClient
	ctx       context.Context
	cancel    context.CancelFunc
	jobs      chan string
	pending   sync.Map
	wg        sync.WaitGroup
	closeOnce sync.Once
	closeDeps func() error
	closeErr  error
}

// New 借用外部管理的连接，db 必须是主库根句柄，表需预先按 schema.sql 创建。
// 常规独立接入使用 Open；New 不关闭外部连接。
func New(ctx context.Context, db *gorm.DB, rdb redis.UniversalClient, cfg Config) (*Allocator, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if err := validateDB(db); err != nil {
		return nil, err
	}
	if cfg.Mode == ModeFast {
		if err := validateRedis(rdb); err != nil {
			return nil, err
		}
	}
	durableStore, err := newStore(ctx, db, cfg)
	if err != nil {
		return nil, fmt.Errorf("mysql: %w", err)
	}
	bg, cancel := context.WithCancel(context.Background())
	a := &Allocator{
		cfg:    cfg,
		store:  durableStore,
		rdb:    rdb,
		ctx:    bg,
		cancel: cancel,
		jobs:   make(chan string, prefetchQueueSize),
	}
	if cfg.Mode == ModeFast {
		for i := 0; i < cfg.Workers; i++ {
			a.wg.Add(1)
			go a.worker()
		}
	}
	return a, nil
}

// Close 幂等停止预加载并关闭 Open 创建的连接；New 借用的连接仍归调用方。
// 调用方应先停止取号并等待在途调用结束。
func (a *Allocator) Close() error {
	a.closeOnce.Do(func() {
		a.cancel()
		a.wg.Wait()
		if a.closeDeps != nil {
			a.closeErr = a.closeDeps()
		}
	})
	return a.closeErr
}

// Next 为 id 对应的分组获取一个 seq ID，从 1 开始；失败或结果丢失可能留下空洞。
func (a *Allocator) Next(ctx context.Context, id string) (int64, error) {
	r, err := a.Allocate(ctx, id, 1)
	if err != nil {
		return 0, err
	}
	return r.Start, nil
}

// NextAfter allocates one number strictly greater than floor. It atomically
// skips cached numbers below the floor and reserves above it in MySQL when
// needed; work does not grow with the distance from the current cursor.
// Skipped numbers and allocations are never returned, including on failure.
func (a *Allocator) NextAfter(ctx context.Context, id string, floor int64) (int64, error) {
	r, err := a.allocateAfter(ctx, id, 1, floor)
	if err != nil {
		return 0, err
	}
	return r.Start, nil
}

func validateID(id string) error {
	value, err := strconv.ParseUint(id, 10, 64)
	if err != nil || strconv.FormatUint(value, 10) != id {
		return errors.New("conversation ID must be a canonical unsigned 64-bit decimal integer")
	}
	return nil
}

// 对命名空间和分组键一起哈希，避免外部输入控制 hash tag 或分隔符。
func (a *Allocator) keys(id string) (string, string) {
	hash := sha256.Sum256([]byte(a.cfg.Namespace + "\x00" + id))
	key := "seq:{" + hex.EncodeToString(hash[:]) + "}"
	return key + ":state", key + ":lock"
}

// Allocate 获取连续闭区间；fast 模式的所有实例通过 Redis 原子消费共享号段。
func (a *Allocator) Allocate(ctx context.Context, id string, n int64) (Range, error) {
	return a.allocateAfter(ctx, id, n, 0)
}

func (a *Allocator) allocateAfter(ctx context.Context, id string, n, floor int64) (Range, error) {
	if err := validateID(id); err != nil {
		return Range{}, err
	}
	if n < 1 || n > a.cfg.BlockSize {
		return Range{}, errors.New("count must be 1..block size")
	}
	if floor < 0 {
		return Range{}, errors.New("floor must not be negative")
	}
	if floor > MaxSeq-n {
		return Range{}, ErrExhausted
	}
	if err := a.ctx.Err(); err != nil {
		return Range{}, err
	}
	if a.cfg.Mode == ModeStrict {
		end, err := a.store.reserveAfter(ctx, id, n, floor)
		if err != nil {
			return Range{}, err
		}
		return Range{
			Start: end - n + 1,
			End:   end,
		}, nil
	}
	// 即使调用方没有截止时间，也限制冷启动和补段竞争的等待时间。
	ctx, cancel := context.WithTimeout(ctx, allocationTimeout)
	defer cancel()
	key, lock := a.keys(id)
	keys := []string{key, lock}
	for {
		r, ready, err := a.takeAfter(ctx, id, keys, n, floor)
		if err != nil {
			return Range{}, fmt.Errorf("redis allocation (outcome may be unknown): %w", err)
		}
		if ready {
			return r, nil
		}
		published, err := a.refillAfter(ctx, id, keys, n, false, floor)
		if err != nil {
			return Range{}, err
		}
		if published {
			continue
		}
		if err := pause(ctx); err != nil {
			return Range{}, err
		}
	}
}

// Malloc 兼容 OpenIM，返回分配前的游标，调用方使用 base+1 到 base+size。
// size=0 查询游标；缓存丢失时的语义见 Status。
func (a *Allocator) Malloc(ctx context.Context, id string, size int64) (int64, error) {
	if size == 0 {
		status, err := a.Status(ctx, id)
		return status.Cursor, err
	}
	r, err := a.Allocate(ctx, id, size)
	if err != nil {
		return 0, err
	}
	return r.Start - 1, nil
}

// Warm 预留当前段和备用段，不消费序列号；strict 模式不支持预留。
func (a *Allocator) Warm(ctx context.Context, id string) error {
	if err := a.ctx.Err(); err != nil {
		return err
	}
	if err := validateID(id); err != nil {
		return err
	}
	if a.cfg.Mode == ModeStrict {
		return errors.New("strict mode does not preallocate")
	}
	ctx, cancel := context.WithTimeout(ctx, allocationTimeout)
	defer cancel()
	key, lock := a.keys(id)
	keys := []string{key, lock}
	for {
		published, err := a.refill(ctx, id, keys, a.cfg.BlockSize, true)
		if err != nil {
			return err
		}
		exists, err := a.rdb.HExists(ctx, key, "next_start").Result()
		if err != nil {
			return err
		}
		if exists {
			return nil
		}
		if published {
			continue
		}
		if err := pause(ctx); err != nil {
			return err
		}
	}
}
