package repo

import (
	"context"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
)

type MessagePinRepository interface {
	CreateTx(ctx context.Context, tx *gorm.DB, data *po.MessagePin) error
	UnpinTx(ctx context.Context, tx *gorm.DB, convID uint64, msgSeq uint64, uid uint64, now uint64) error
	List(ctx context.Context, convID uint64, beforeID uint64, limit uint32) ([]*po.MessagePin, error)
}
type messagePinRepository struct{ db *gorm.DB }

func NewMessagePinRepository(db *gorm.DB) MessagePinRepository { return &messagePinRepository{db: db} }
func (r *messagePinRepository) CreateTx(ctx context.Context, tx *gorm.DB, data *po.MessagePin) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "conv_id"}, {Name: "msg_seq"}}, DoUpdates: clause.AssignmentColumns([]string{"operator_uid", "pinned_ts", "updated_ts", "deleted_ts"})}).Create(data).Error; err != nil {
		return fmt.Errorf("create message_pin: %w", err)
	}
	return nil
}
func (r *messagePinRepository) UnpinTx(ctx context.Context, tx *gorm.DB, convID uint64, msgSeq uint64, uid uint64, now uint64) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	err := tx.WithContext(ctx).Table("message_pin").Where("conv_id=? AND msg_seq=? AND deleted_ts=0", convID, msgSeq).Updates(map[string]any{"operator_uid": uid, "deleted_ts": now, "updated_ts": now}).Error
	if err != nil {
		return fmt.Errorf("unpin message: %w", err)
	}
	return nil
}
func (r *messagePinRepository) List(ctx context.Context, convID uint64, beforeID uint64, limit uint32) ([]*po.MessagePin, error) {
	var data []*po.MessagePin
	q := r.db.WithContext(ctx).Select("pin_id,conv_id,msg_seq,pinned_ts").Where("conv_id=? AND deleted_ts=0", convID)
	if beforeID > 0 {
		q = q.Where("pin_id<?", beforeID)
	}
	if err := q.Order("pin_id DESC").Limit(int(limit)).Find(&data).Error; err != nil {
		return nil, fmt.Errorf("query pinned messages: %w", err)
	}
	return data, nil
}
