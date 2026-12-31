package seqb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

const (
	refillTimeout = 3 * time.Second // MySQL 预留和后台任务的时限，短于锁租期。
	refillLease   = 10 * time.Second
	retryInterval = 5 * time.Millisecond
)

func pause(ctx context.Context) error {
	timer := time.NewTimer(retryInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (a *Allocator) enqueue(id string) {
	if _, loaded := a.pending.LoadOrStore(id, true); loaded {
		return
	}
	select {
	case a.jobs <- id:
	default:
		a.pending.Delete(id)
	}
}

func (a *Allocator) worker() {
	defer a.wg.Done()
	for {
		select {
		case <-a.ctx.Done():
			return
		case id := <-a.jobs:
			ctx, cancel := context.WithTimeout(a.ctx, refillTimeout)
			key, lock := a.keys(id)
			_, err := a.refill(ctx, id, []string{key, lock}, 0, false)
			cancel()
			a.pending.Delete(id)
			if err != nil && a.ctx.Err() == nil {
				slog.Warn("seq prefetch failed; foreground will retry", "conversation", id, "error", err)
			}
		}
	}
}

// refill 返回是否确认发布成功；竞争中、无需补段或发布被拒绝时返回 false。
func (a *Allocator) refill(ctx context.Context, id string, keys []string, n int64, force bool) (bool, error) {
	return a.refillAfter(ctx, id, keys, n, force, 0)
}

func (a *Allocator) refillAfter(ctx context.Context, id string, keys []string, n int64, force bool, floor int64) (bool, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return false, err
	}
	token := hex.EncodeToString(random[:])
	values, err := acquireScript.Run(
		ctx,
		a.rdb,
		keys,
		token,
		refillLease.Milliseconds(),
		n,
		a.cfg.PrefetchThreshold,
		force,
	).StringSlice()
	if err != nil {
		return false, err
	}
	if len(values) == 1 && values[0] == "0" {
		return false, nil
	}
	if len(values) != 3 || values[0] != "1" {
		return false, errors.New("invalid refill script result")
	}
	serverID := values[1]
	if len(serverID) != 40 {
		return false, errors.New("invalid Redis server ID")
	}
	epoch := values[2]
	token += ":" + serverID
	published := false
	defer func() {
		// install 成功时已原子删除锁；错误或结果不确定时仍按 token 清理。
		if published {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = unlockScript.Run(cleanup, a.rdb, keys[1:], token).Err()
	}()

	// MySQL 独立提交后才发布；暂停或网络延迟可能超过锁租期，发布仍须校验归属。
	dbCtx, cancel := context.WithTimeout(ctx, refillTimeout)
	segment, err := a.store.reserveSegmentAfter(dbCtx, id, a.cfg.BlockSize, floor)
	cancel()
	if err != nil {
		return false, fmt.Errorf("reserve segment: %w", err)
	}
	installed, err := installScript.Run(
		ctx,
		a.rdb,
		keys,
		token,
		epoch,
		segment.Start,
		segment.End,
		serverID,
	).Int64()
	// 发布被拒绝时放弃该号段，下次取号重新补段，避免重复发号。
	published = err == nil && installed == 1
	return published, err
}
