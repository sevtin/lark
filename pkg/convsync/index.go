package convsync

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/fx"
	"gorm.io/gorm"

	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xlog"
	"lark/pkg/common/xmysql"
)

const (
	// 限制一次事务的记录数和一轮轮询连续处理的满批数。
	projectionBatchSize = 500
	maxBatchesPerPoll   = 32
	pollInterval        = 100 * time.Millisecond
)

// Index projects a durable, coalescing outbox into a range-query index.
// Source writers never acquire this clock; only indexers serialize each committed batch.
type Index struct {
	DB      *gorm.DB
	Clock   repo.ConversationSyncClockRepository
	Pending repo.ConversationSyncPendingRepository
	Changes repo.ConversationSyncChangeRepository
}

func NewIndex(db *gorm.DB) *Index {
	return &Index{
		DB:      db,
		Clock:   repo.NewConversationSyncClockRepository(db),
		Pending: repo.NewConversationSyncPendingRepository(db),
		Changes: repo.NewConversationSyncChangeRepository(db),
	}
}

func (i *Index) Project(ctx context.Context) (int, error) {
	oldestAge, exists, err := i.Pending.OldestAge(ctx)
	if err != nil || !exists {
		return 0, err
	}
	started := time.Now()
	tx, err := xmysql.BeginTx(ctx, i.DB)
	if err != nil {
		return 0, fmt.Errorf("begin sync index batch: %w", err)
	}
	defer xmysql.Rollback(tx)
	lockStarted := time.Now()
	position, err := i.Clock.LockTx(ctx, tx)
	if err != nil {
		return 0, err
	}
	clockWait := time.Since(lockStarted)
	pending, err := i.Pending.TakeTx(ctx, tx, projectionBatchSize)
	if err != nil {
		return 0, err
	}
	if len(pending) == 0 {
		xlog.Debugf("conversation sync no claimable rows: oldest_ms=%d clock_wait=%s", oldestAge.Milliseconds(), clockWait)
		return 0, nil
	}
	revision := position.Revision + 1
	changes := make([]*po.ConversationSyncChange, len(pending))
	shared := 0
	for n, row := range pending {
		if row.Uid == 0 {
			shared++
		}
		changes[n] = &po.ConversationSyncChange{Uid: row.Uid, ConvId: row.ConvId, Revision: revision}
	}
	if err := i.Changes.UpsertTx(ctx, tx, changes); err != nil {
		return 0, err
	}
	if err := i.Pending.DeleteTx(ctx, tx, pending); err != nil {
		return 0, err
	}
	if err := i.Clock.AdvanceTx(ctx, tx, revision); err != nil {
		return 0, err
	}
	if err := xmysql.Commit(tx); err != nil {
		return 0, fmt.Errorf("commit sync index batch: %w", err)
	}
	xlog.Debugf("conversation sync projected: revision=%d rows=%d shared=%d personal=%d full=%t oldest_ms=%d clock_wait=%s duration=%s",
		revision, len(pending), shared, len(pending)-shared, len(pending) == projectionBatchSize, oldestAge.Milliseconds(), clockWait, time.Since(started))
	return len(pending), nil
}

// run retries durable pending work after transient failures and stops with the application.
func (i *Index) run(ctx context.Context) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		for range maxBatchesPerPoll {
			if ctx.Err() != nil {
				return
			}
			n, err := i.Project(ctx)
			if err != nil {
				if ctx.Err() == nil {
					xlog.Errorf("project conversation sync index: %v", err)
				}
				break
			}
			if n < projectionBatchSize {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// RegisterLifecycle runs only the index owned by the hosting service's database.
func RegisterLifecycle(lifecycle fx.Lifecycle, index *Index) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	lifecycle.Append(fx.Hook{
		OnStart: func(context.Context) error {
			go func() { defer close(done); index.run(ctx) }()
			return nil
		},
		OnStop: func(stop context.Context) error {
			cancel()
			select {
			case <-done:
				return nil
			case <-stop.Done():
				return stop.Err()
			}
		},
	})
}
