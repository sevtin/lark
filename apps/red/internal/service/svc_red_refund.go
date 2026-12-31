package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"gorm.io/gorm"

	"lark/apps/internal/funding"
	"lark/domain/cache"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	"lark/pkg/fundingwire"
	dto "lark/pkg/proto/dto_red"
	mq "lark/pkg/proto/pb_mq"
	msg "lark/pkg/proto/pb_msg"
)

// returnEnvelope先持久化受理事实，再执行原单入账；监听、主动退还、scheduler复用此规则。
func (s *redService) returnEnvelope(ctx context.Context, id uint64) (uint32, *dto.RedEnvelopeState, error) {
	ctx, cancel := context.WithTimeout(ctx, funding.ReturnProcessingBudget)
	defer cancel()
	leased, release, err := s.d.Expiry.Acquire(ctx, cache.FundingEnvelope, id)
	if errors.Is(err, cache.ErrFundingLockBusy) {
		return constant.ReturnContended, nil, nil
	}
	if err != nil {
		return 0, nil, err
	}
	defer release()
	row, shouldSettle, err := s.acceptEnvelopeReturn(leased, id)
	if err != nil {
		return 0, row, err
	}
	if row.Status == constant.EnvelopeReturned {
		return constant.ReturnCompleted, row, nil
	}
	if row.Status == constant.EnvelopeClaimed {
		return constant.ReturnSettled, row, nil
	}
	if !shouldSettle {
		return constant.ReturnNotDue, row, nil
	}
	original, err := s.original(leased, id)
	if err != nil {
		s.scheduleEnvelopeRetry(ctx, row)
		return 0, row, err
	}
	posted, err := s.settleEnvelopeReturn(leased, row, original)
	if err != nil {
		// 失败回写只能使用受理时的标记，不能借用另一个worker读到的新标记。
		s.scheduleEnvelopeRetry(ctx, row)
		return 0, posted, err
	}
	if posted.Status == constant.EnvelopeReturned {
		return constant.ReturnCompleted, posted, nil
	}
	if posted.Status == constant.EnvelopeClaimed {
		return constant.ReturnSettled, posted, nil
	}
	return constant.ReturnNotDue, posted, nil
}

func (s *redService) acceptEnvelopeReturn(ctx context.Context, id uint64) (*dto.RedEnvelopeState, bool, error) {
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		return nil, false, err
	}
	defer xmysql.Rollback(tx)
	row, err := s.d.Envelopes.GetTx(ctx, tx, id)
	if err != nil {
		return nil, false, err
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return row, false, err
	}
	if row.Status == constant.EnvelopeClaimed || row.Status == constant.EnvelopeReturned {
		return row, false, nil
	}
	if row.Status == constant.EnvelopeAvailable {
		if now < row.ExpiresTs {
			return row, false, nil
		}
		if err := s.d.Envelopes.UpdateTx(ctx, tx, id, constant.EnvelopeAvailable, map[string]any{"status": constant.EnvelopeReturning, "next_retry_ts": uint64(0), "updated_ts": now}); err != nil {
			return row, false, err
		}
		row.Status, row.NextRetryTs = constant.EnvelopeReturning, 0
	}
	if row.Status != constant.EnvelopeReturning {
		return row, false, fmt.Errorf("invalid envelope return state %d", row.Status)
	}
	shouldSettle := row.NextRetryTs <= now
	if shouldSettle {
		// 在释放主单锁前发布尝试租约；丢失Redis锁的旧worker不能影响后续尝试。
		next := now + uint64(funding.ReturnAttemptLease.Milliseconds())
		if err := s.d.Envelopes.UpdateTx(ctx, tx, id, constant.EnvelopeReturning, map[string]any{"next_retry_ts": next, "updated_ts": now}); err != nil {
			return row, false, err
		}
		row.NextRetryTs = next
	}
	if err := xmysql.Commit(tx); err != nil {
		return row, false, err
	}
	return row, shouldSettle, nil
}

func (s *redService) settleEnvelopeReturn(ctx context.Context, observed *dto.RedEnvelopeState, original *mq.MQFundingEvent) (*dto.RedEnvelopeState, error) {
	id := observed.EnvelopeId
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		return nil, err
	}
	defer xmysql.Rollback(tx)
	row, err := s.d.Envelopes.GetTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if row.Status != constant.EnvelopeReturning {
		return row, nil
	}
	if row.RetryCount != observed.RetryCount || row.NextRetryTs != observed.NextRetryTs {
		return row, nil
	}
	wallet, err := s.d.Wallets.GetTx(ctx, tx, row.SenderWalletId)
	if err != nil {
		return row, err
	}
	if wallet.Uid != row.SenderUid || wallet.Currency != constant.WalletCurrency || wallet.AssetType != constant.WalletAssetCurrency {
		return row, errors.New("original envelope wallet identity mismatch")
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return row, err
	}
	if err := s.d.Ledger.CreditTx(ctx, tx, wallet, row.RemainingAmount, constant.WalletBizEnvelopeReturn, row.EnvelopeId, now); err != nil {
		return row, err
	}
	if err := s.d.Envelopes.UpdateTx(ctx, tx, id, constant.EnvelopeReturning, map[string]any{
		"status":           constant.EnvelopeReturned,
		"refunded_amount":  row.RemainingAmount,
		"refunded_count":   row.RemainingCount,
		"remaining_amount": uint64(0),
		"remaining_count":  uint32(0),
		"finished_ts":      now,
		"updated_ts":       now,
	}); err != nil {
		return row, err
	}
	eventID := uint64(xsnowflake.NewSnowflakeID())
	body := &msg.RedEnvelopeRefundMsg{
		EventId:        eventID,
		EnvelopeId:     id,
		SenderUid:      row.SenderUid,
		AssetType:      msg.WalletAssetType(constant.WalletAssetCurrency),
		Currency:       constant.WalletCurrency,
		RefundedAmount: row.RemainingAmount,
		RefundedCount:  row.RemainingCount,
		FinishedTs:     now,
	}
	frame, err := fundingwire.New(eventID, id, original.ServerEpoch, original.Conversation, body)
	if err != nil {
		return row, err
	}
	if err := s.d.Recorder.MessageTx(ctx, tx, frame, now); err != nil {
		return row, err
	}
	if err := xmysql.Commit(tx); err != nil {
		return row, fmt.Errorf("commit envelope return; result may be unknown: %w", err)
	}
	row.Status, row.FinishedTs = constant.EnvelopeReturned, now
	row.RefundedAmount, row.RefundedCount = row.RemainingAmount, row.RemainingCount
	row.RemainingAmount, row.RemainingCount = 0, 0
	return row, nil
}

func (s *redService) scheduleEnvelopeRetry(parent context.Context, observed *dto.RedEnvelopeState) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), funding.ReturnRetryWriteBudget)
	defer cancel()
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		slog.Error("begin envelope retry schedule", "envelope_id", observed.EnvelopeId, "error", err)
		return
	}
	defer xmysql.Rollback(tx)
	current, err := s.d.Envelopes.GetTx(ctx, tx, observed.EnvelopeId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return
	}
	if err != nil {
		slog.Error("lock envelope retry schedule", "error", err)
		return
	}
	if current.Status != constant.EnvelopeReturning || current.RetryCount != observed.RetryCount || current.NextRetryTs != observed.NextRetryTs {
		return
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err == nil {
		_, err = s.d.Envelopes.StoreRetryTx(ctx, tx, current.EnvelopeId, observed.RetryCount, observed.NextRetryTs, funding.RetryAt(now, current.RetryCount, current.EnvelopeId), now)
	}
	if err == nil {
		err = xmysql.Commit(tx)
	}
	if err != nil {
		slog.Error("persist envelope return retry", "envelope_id", observed.EnvelopeId, "error", err)
	}
}
