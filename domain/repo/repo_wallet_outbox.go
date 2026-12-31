package repo

import (
	"context"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	dto "lark/pkg/proto/dto_wallet"
)

const (
	walletOutboxPending uint32 = 0 // 等待投递或租约到期后重试。
	walletOutboxAcked   uint32 = 1 // 已确认投递。
	walletOutboxPaused  uint32 = 2 // 暂停自动投递，保留原始资金事实。
)

type WalletOutboxRepository interface {
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.WalletOutbox) error
	ByBusiness(ctx context.Context, eventType uint32, bizID uint64) (*dto.WalletOutboxState, error)
	ClaimTx(ctx context.Context, tx *gorm.DB, eventTypes []uint32, token []byte, now uint64, leaseUntil uint64, limit int) ([]*dto.WalletOutboxState, error)
	Ack(ctx context.Context, eventID uint64, token []byte, now uint64) error
	Retry(ctx context.Context, eventID uint64, token []byte, next uint64, pause bool) error
}

type walletOutboxRepo struct{ db *gorm.DB }

func NewWalletOutboxRepository(db *gorm.DB) WalletOutboxRepository { return &walletOutboxRepo{db: db} }

func (r *walletOutboxRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.WalletOutbox) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create wallet event: %w", err)
	}
	return nil
}

func (r *walletOutboxRepo) ByBusiness(ctx context.Context, eventType uint32, bizID uint64) (*dto.WalletOutboxState, error) {
	var row dto.WalletOutboxState
	if err := xmysql.UsePrimary(r.db).
		WithContext(ctx).
		Table("wallet_outbox").
		Select("event_id,event_type,biz_id,payload").
		Where("event_type=? AND biz_id=?", eventType, bizID).
		Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read original funding event: %w", err)
	}
	return &row, nil
}

func (r *walletOutboxRepo) ClaimTx(ctx context.Context, tx *gorm.DB, eventTypes []uint32, token []byte, now uint64, leaseUntil uint64, limit int) ([]*dto.WalletOutboxState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var rows []*dto.WalletOutboxState
	if err := tx.WithContext(ctx).
		Table("wallet_outbox").
		Select("event_id,event_type,biz_id,payload,attempts").
		Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
		Where("delivery_status=? AND available_ts<=? AND event_type IN ?", walletOutboxPending, now, eventTypes).
		Order("available_ts ASC,event_id ASC").
		Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("claim funding events: %w", err)
	}
	if len(rows) == 0 {
		return rows, nil
	}
	ids := make([]uint64, len(rows))
	for i, row := range rows {
		ids[i] = row.EventId
	}
	q := tx.WithContext(ctx).
		Table("wallet_outbox").
		Where("event_id IN ? AND delivery_status=?", ids, walletOutboxPending).
		Updates(map[string]any{"claim_token": token, "available_ts": leaseUntil, "attempts": gorm.Expr("attempts+1")})
	if q.Error != nil {
		return nil, fmt.Errorf("lease funding events: %w", q.Error)
	}
	if q.RowsAffected != int64(len(rows)) {
		return nil, fmt.Errorf("lease funding events: %w", ErrWalletStateChanged)
	}
	return rows, nil
}

func (r *walletOutboxRepo) Ack(ctx context.Context, eventID uint64, token []byte, now uint64) error {
	if err := r.db.WithContext(ctx).
		Table("wallet_outbox").
		Where("event_id=? AND delivery_status=? AND claim_token=?", eventID, walletOutboxPending, token).
		Updates(map[string]any{"delivery_status": walletOutboxAcked, "acked_ts": now, "claim_token": nil}).Error; err != nil {
		return fmt.Errorf("ack funding event: %w", err)
	}
	return nil
}

func (r *walletOutboxRepo) Retry(ctx context.Context, eventID uint64, token []byte, next uint64, pause bool) error {
	state := walletOutboxPending
	if pause {
		state = walletOutboxPaused
	}
	if err := r.db.WithContext(ctx).
		Table("wallet_outbox").
		Where("event_id=? AND delivery_status=? AND claim_token=?", eventID, walletOutboxPending, token).
		Updates(map[string]any{"delivery_status": state, "available_ts": next, "claim_token": nil}).Error; err != nil {
		return fmt.Errorf("retry funding event: %w", err)
	}
	return nil
}
