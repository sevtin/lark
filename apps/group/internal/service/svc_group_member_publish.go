package service

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"lark/pkg/common/xlog"
	"lark/pkg/common/xmysql"
)

const (
	// memberBatchPublishInterval 是成员任务发布器轮询待发布任务的间隔。
	memberBatchPublishInterval = 250 * time.Millisecond
	// memberBatchPublishDBTimeout 是成员任务领取或标记已发布的单次数据库超时。
	memberBatchPublishDBTimeout = 5 * time.Second
)

type MemberBatchPublisher interface {
	PushBuffer(message []byte, key string) (int32, int64, error)
}

// dispatchMemberBatches publishes durable intent after the accepting transaction commits.
// A crash after publish can duplicate a message; the batch row is its idempotency key.
func (s *groupService) dispatchMemberBatches(ctx context.Context, producer MemberBatchPublisher) {
	ticker := time.NewTicker(memberBatchPublishInterval)
	defer ticker.Stop()
	for {
		if err := s.publishMemberBatches(ctx, producer); err != nil && ctx.Err() == nil {
			xlog.Errorf("publish group member batches: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *groupService) publishMemberBatches(ctx context.Context, producer MemberBatchPublisher) error {
	claimCtx, cancelClaim := context.WithTimeout(ctx, memberBatchPublishDBTimeout)
	defer cancelClaim()
	tx, err := xmysql.BeginTx(claimCtx, s.db)
	if err != nil {
		return fmt.Errorf("begin group batch dispatch: %w", err)
	}
	defer xmysql.Rollback(tx)
	rows, err := s.memberBatches.ClaimTx(claimCtx, tx, uint64(s.nowMillis()))
	if err != nil {
		return err
	}
	if err = xmysql.Commit(tx); err != nil {
		return fmt.Errorf("commit group batch claims: %w", err)
	}
	cancelClaim()
	for _, row := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, _, err = producer.PushBuffer([]byte(strconv.FormatUint(row.BatchId, 10)), strconv.FormatUint(row.ConvId, 10)); err != nil {
			return err
		}
		markCtx, cancelMark := context.WithTimeout(ctx, memberBatchPublishDBTimeout)
		err = s.memberBatches.MarkPublished(markCtx, row.BatchId, uint64(s.nowMillis()))
		cancelMark()
		if err != nil {
			return err
		}
	}
	return nil
}
