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
	dto "lark/pkg/proto/dto_wallet"
	mq "lark/pkg/proto/pb_mq"
	msg "lark/pkg/proto/pb_msg"
)

var errTransferExpired = errors.New("transfer is already expired")

// returnTransfer先持久化受理事实，再执行原单入账；监听、主动退还、scheduler复用此规则。
func (s *walletService) returnTransfer(ctx context.Context, id uint64, receiver uint64, active bool) (uint32, *dto.WalletTransferState, error) {
	ctx, cancel := context.WithTimeout(ctx, funding.ReturnProcessingBudget)
	defer cancel()
	leased, release, err := s.d.Expiry.Acquire(ctx, cache.FundingTransfer, id)
	if errors.Is(err, cache.ErrFundingLockBusy) {
		return constant.ReturnContended, nil, nil
	}
	if err != nil {
		return 0, nil, err
	}
	defer release()
	row, shouldSettle, err := s.acceptTransferReturn(leased, id, receiver, active)
	if err != nil {
		return 0, row, err
	}
	if row.TransferStatus == constant.TransferReturned {
		return constant.ReturnCompleted, row, nil
	}
	if row.TransferStatus == constant.TransferReceived {
		return constant.ReturnSettled, row, nil
	}
	if !shouldSettle {
		return constant.ReturnNotDue, row, nil
	}
	original, err := s.original(leased, constant.WalletEventTransferPay, id)
	if err != nil {
		s.scheduleTransferRetry(ctx, row)
		return 0, row, err
	}
	posted, err := s.settleTransferReturn(leased, row, original)
	if err != nil {
		// 失败回写只能使用受理时的标记，不能借用另一个worker读到的新标记。
		s.scheduleTransferRetry(ctx, row)
		return 0, posted, err
	}
	if posted.TransferStatus == constant.TransferReturned {
		return constant.ReturnCompleted, posted, nil
	}
	if posted.TransferStatus == constant.TransferReceived {
		return constant.ReturnSettled, posted, nil
	}
	return constant.ReturnNotDue, posted, nil
}

func (s *walletService) acceptTransferReturn(ctx context.Context, id uint64, receiver uint64, active bool) (*dto.WalletTransferState, bool, error) {
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		return nil, false, err
	}
	defer xmysql.Rollback(tx)
	row, err := s.d.Transfers.GetTx(ctx, tx, id)
	if err != nil {
		return nil, false, err
	}
	if active && row.ReceiverUid != receiver {
		return row, false, funding.ErrPermission
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return row, false, err
	}
	if row.TransferStatus == constant.TransferReceived || row.TransferStatus == constant.TransferReturned {
		return row, false, nil
	}
	if row.TransferStatus == constant.TransferWaiting {
		kind := constant.TransferRefundExpired
		if active {
			if now >= row.ExpiresTs {
				return row, false, errTransferExpired
			}
			kind = constant.TransferRefundReceiver
		} else if now < row.ExpiresTs {
			return row, false, nil
		}
		if err := s.d.Transfers.UpdateTx(ctx, tx, id, constant.TransferWaiting, map[string]any{"transfer_status": constant.TransferReturning, "refund_type": kind, "refund_requested_ts": now, "next_retry_ts": uint64(0), "updated_ts": now}); err != nil {
			return row, false, err
		}
		row.TransferStatus, row.RefundType, row.RefundRequestedTs, row.NextRetryTs = constant.TransferReturning, kind, now, 0
	}
	if row.TransferStatus != constant.TransferReturning {
		return row, false, fmt.Errorf("invalid transfer return state %d", row.TransferStatus)
	}
	shouldSettle := row.NextRetryTs <= now
	if shouldSettle {
		// 在释放主单锁前发布尝试租约；丢失Redis锁的旧worker不能影响后续尝试。
		next := now + uint64(funding.ReturnAttemptLease.Milliseconds())
		if err := s.d.Transfers.UpdateTx(ctx, tx, id, constant.TransferReturning, map[string]any{"next_retry_ts": next, "updated_ts": now}); err != nil {
			return row, false, err
		}
		row.NextRetryTs = next
	}
	if err := xmysql.Commit(tx); err != nil {
		return row, false, fmt.Errorf("commit transfer return acceptance: %w", err)
	}
	return row, shouldSettle, nil
}

func (s *walletService) settleTransferReturn(ctx context.Context, observed *dto.WalletTransferState, original *mq.MQFundingEvent) (*dto.WalletTransferState, error) {
	id := observed.TransferId
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		return nil, err
	}
	defer xmysql.Rollback(tx)
	row, err := s.d.Transfers.GetTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if row.TransferStatus != constant.TransferReturning {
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
		return row, errors.New("original transfer wallet identity mismatch")
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return row, err
	}
	if err := s.d.Ledger.CreditTx(ctx, tx, wallet, row.Amount, constant.WalletBizTransferReturn, row.TransferId, now); err != nil {
		return row, err
	}
	if err := s.d.Transfers.UpdateTx(ctx, tx, id, constant.TransferReturning, map[string]any{"transfer_status": constant.TransferReturned, "refunded_ts": now, "updated_ts": now}); err != nil {
		return row, err
	}
	eventID := uint64(xsnowflake.NewSnowflakeID())
	body := &msg.TransferRefundMsg{
		EventId:           eventID,
		TransferId:        id,
		SenderUid:         row.SenderUid,
		ReceiverUid:       row.ReceiverUid,
		AssetType:         msg.WalletAssetType(constant.WalletAssetCurrency),
		Currency:          constant.WalletCurrency,
		Amount:            row.Amount,
		RefundType:        msg.TransferRefundType(row.RefundType),
		RefundRequestedTs: row.RefundRequestedTs,
		RefundedTs:        now,
	}
	frame, err := fundingwire.New(eventID, id, original.ServerEpoch, original.Conversation, body)
	if err != nil {
		return row, err
	}
	if err := s.d.Recorder.MessageTx(ctx, tx, frame, now); err != nil {
		return row, err
	}
	if err := xmysql.Commit(tx); err != nil {
		return row, fmt.Errorf("commit transfer return; result may be unknown: %w", err)
	}
	row.TransferStatus, row.RefundedTs = constant.TransferReturned, now
	return row, nil
}

func (s *walletService) scheduleTransferRetry(parent context.Context, observed *dto.WalletTransferState) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), funding.ReturnRetryWriteBudget)
	defer cancel()
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		slog.Error("begin transfer retry schedule", "transfer_id", observed.TransferId, "error", err)
		return
	}
	defer xmysql.Rollback(tx)
	current, err := s.d.Transfers.GetTx(ctx, tx, observed.TransferId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return
	}
	if err != nil {
		slog.Error("lock transfer retry schedule", "error", err)
		return
	}
	if current.TransferStatus != constant.TransferReturning || current.RetryCount != observed.RetryCount || current.NextRetryTs != observed.NextRetryTs {
		return
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err == nil {
		_, err = s.d.Transfers.StoreRetryTx(ctx, tx, current.TransferId, observed.RetryCount, observed.NextRetryTs, funding.RetryAt(now, current.RetryCount, current.TransferId), now)
	}
	if err == nil {
		err = xmysql.Commit(tx)
	}
	if err != nil {
		slog.Error("persist transfer return retry", "transfer_id", observed.TransferId, "error", err)
	}
}
