package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/gorm"

	"lark/domain/cache"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_red"
)

const reservationCleanupTimeout = 2 * time.Second

// ensureReady从同一主库快照恢复固定份额。Redis只提供候选，不能据此入账。
func (s *redService) ensureReady(ctx context.Context, id uint64) error {
	tx, err := xmysql.BeginReadOnlyTx(ctx, s.d.DB)
	if err != nil {
		return err
	}
	defer xmysql.Rollback(tx)
	row, err := s.d.Envelopes.ReadTx(ctx, tx, id)
	if err != nil {
		return err
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return err
	}
	if row.Status != constant.EnvelopeAvailable || now >= row.ExpiresTs {
		return nil
	}
	shares, err := s.d.Shares.ListTx(ctx, tx, id, 0, int(constant.EnvelopeMaximumShares))
	if err != nil {
		return err
	}
	claimed, err := s.d.Claims.ClaimedSharesTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := xmysql.Commit(tx); err != nil {
		return err
	}
	used := make(map[uint32]bool, len(claimed))
	for _, number := range claimed {
		used[number] = true
	}
	available := make([]*dto.RedEnvelopeShareState, 0, len(shares))
	for _, share := range shares {
		if !used[share.ShareNo] {
			available = append(available, share)
		}
	}
	if len(shares) != int(row.TotalCount) || len(available) != int(row.RemainingCount) {
		return errors.New("envelope allocation does not match committed claims")
	}
	state, err := s.d.Cache.State(ctx, id)
	if err != nil && !errors.Is(err, cache.ErrEnvelopeNotReady) {
		return err
	}
	if state != nil && state.Ready && state.Expires == row.ExpiresTs && state.Available+state.Reserved == int64(row.RemainingCount) {
		return nil
	}
	return s.d.Cache.Build(ctx, id, row.ExpiresTs, now, available)
}

// resolveReservation先锁主单确认原事务结果，再释放精确的代次/令牌。
// 提交结果未知或清理失败时保留候选，后台回收会再次核验。
func (s *redService) resolveReservation(ctx context.Context, reservation *cache.EnvelopeReservation) error {
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		return err
	}
	defer xmysql.Rollback(tx)
	row, err := s.d.Envelopes.GetTx(ctx, tx, reservation.EnvelopeID)
	if err != nil {
		return err
	}
	share, err := s.d.Shares.GetTx(ctx, tx, reservation.EnvelopeID, reservation.ShareNo)
	validShare := err == nil && share.Amount == reservation.Amount
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	_, err = s.d.Claims.ByShareTx(ctx, tx, reservation.EnvelopeID, reservation.ShareNo)
	unclaimed := errors.Is(err, gorm.ErrRecordNotFound)
	if err != nil && !unclaimed {
		return err
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return err
	}
	if err := xmysql.Commit(tx); err != nil {
		return err
	}
	if err := s.d.Cache.Release(ctx, reservation, validShare && unclaimed && row.Status == constant.EnvelopeAvailable && now < row.ExpiresTs, now); err != nil {
		return err
	}
	if !validShare {
		return s.ensureReady(ctx, row.EnvelopeId)
	}
	return nil
}

func (s *redService) cleanupReservation(parent context.Context, reservation *cache.EnvelopeReservation) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), reservationCleanupTimeout)
	defer cancel()
	if err := s.resolveReservation(ctx, reservation); err != nil {
		slog.Warn("envelope reservation deferred", "envelope_id", reservation.EnvelopeID, "error", err)
	}
}

// maintainCache使用固定上界及内存游标，持续新增业务也不会阻止回绕。
func (s *redService) MaintainCache(ctx context.Context) error {
	if s.cacheThrough == 0 {
		now, err := xmysql.NowMillis(ctx, s.d.DB)
		if err != nil {
			return err
		}
		s.cacheThrough = now
	}
	rows, err := s.d.Envelopes.Active(ctx, s.cacheAfterTime, s.cacheAfterID, s.cacheThrough, uint64(envelopeValidity.Milliseconds()), cacheMaintenanceBatch)
	if err != nil {
		return err
	}
	var failures []error
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		reservations, err := s.d.Cache.Expired(ctx, row.BizId, cacheMaintenanceBatch)
		if err == nil {
			for _, reservation := range reservations {
				if e := s.resolveReservation(ctx, reservation); e != nil {
					failures = append(failures, e)
				}
			}
		} else {
			failures = append(failures, err)
		}
		if err := s.ensureReady(ctx, row.BizId); err != nil {
			failures = append(failures, fmt.Errorf("restore envelope %d: %w", row.BizId, err))
		}
		s.cacheAfterTime, s.cacheAfterID = row.DueTs, row.BizId
	}
	if len(rows) < cacheMaintenanceBatch {
		s.cacheThrough, s.cacheAfterTime, s.cacheAfterID = 0, 0, 0
	}
	return errors.Join(failures...)
}
