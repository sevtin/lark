package repo

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
)

const (
	// messageOutboxLeaseDuration 规定待发消息被领取后多久可以由其他发布者重新领取。
	messageOutboxLeaseDuration = time.Minute
	// messageOutboxPending 表示事件仍待确认投递。
	messageOutboxPending = 0
	// messageOutboxAcknowledged 表示事件已经确认投递。
	messageOutboxAcknowledged = 1
)

type MessageOutboxRepository interface {
	CreateManyTx(ctx context.Context, tx *gorm.DB, rows []*po.MessageOutbox) error
	CreateTx(ctx context.Context, tx *gorm.DB, data *po.MessageOutbox) error
	ClaimTx(ctx context.Context, tx *gorm.DB, token string, now uint64, limit int) ([]*po.MessageOutbox, error)
	Ack(ctx context.Context, eventID uint64, token string, now uint64) error
}
type messageOutboxRepository struct{ db *gorm.DB }

func NewMessageOutboxRepository(db *gorm.DB) MessageOutboxRepository {
	return &messageOutboxRepository{db: db}
}
func (r *messageOutboxRepository) CreateTx(ctx context.Context, tx *gorm.DB, data *po.MessageOutbox) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(data).Error; err != nil {
		return fmt.Errorf("create message outbox: %w", err)
	}
	return nil
}
func (r *messageOutboxRepository) ClaimTx(ctx context.Context, tx *gorm.DB, token string, now uint64, limit int) ([]*po.MessageOutbox, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var data []*po.MessageOutbox
	if err := tx.WithContext(ctx).Select("event_id,payload").Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Where("delivery_status=? AND available_ts<=? AND payload IS NOT NULL", messageOutboxPending, now).Order("event_id ASC").Limit(limit).Find(&data).Error; err != nil {
		return nil, fmt.Errorf("claim message outbox: %w", err)
	}
	if len(data) == 0 {
		return data, nil
	}
	ids := make([]uint64, 0, len(data))
	for _, item := range data {
		ids = append(ids, item.EventId)
	}
	leaseUntil := now + uint64(messageOutboxLeaseDuration.Milliseconds())
	result := tx.WithContext(ctx).Table("message_outbox").Where("event_id IN ?", ids).Updates(map[string]any{
		"claim_token": token, "available_ts": leaseUntil, "attempts": gorm.Expr("attempts+1"),
	})
	if result.Error != nil {
		return nil, fmt.Errorf("lease message outbox: %w", result.Error)
	}
	if result.RowsAffected != int64(len(ids)) {
		return nil, fmt.Errorf("leased %d of %d claimed message outbox rows", result.RowsAffected, len(ids))
	}
	return data, nil
}
func (r *messageOutboxRepository) Ack(ctx context.Context, eventID uint64, token string, now uint64) error {
	result := r.db.WithContext(ctx).Table("message_outbox").Where("event_id=? AND claim_token=? AND delivery_status=?", eventID, token, messageOutboxPending).Updates(map[string]any{"delivery_status": messageOutboxAcknowledged, "acked_ts": now, "claim_token": nil})
	if result.Error != nil {
		return fmt.Errorf("ack message outbox: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("message outbox lease lost for event %d", eventID)
	}
	return nil
}

func (r *messageOutboxRepository) CreateManyTx(ctx context.Context, tx *gorm.DB, rows []*po.MessageOutbox) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if len(rows) == 0 {
		return nil
	}
	if err := tx.WithContext(ctx).CreateInBatches(rows, messageWriteBatchSize).Error; err != nil {
		return fmt.Errorf("create message_outbox batch: %w", err)
	}
	return nil
}
