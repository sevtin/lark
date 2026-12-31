package repo

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
)

type RedEnvelopeReceiverRepository interface {
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.RedEnvelopeReceiver) error
	CreateManyTx(ctx context.Context, tx *gorm.DB, rows []*po.RedEnvelopeReceiver) error
	Contains(ctx context.Context, envelopeID uint64, uid uint64) (bool, error)
}

type redEnvelopeReceiverRepo struct{ db *gorm.DB }

func NewRedEnvelopeReceiverRepository(db *gorm.DB) RedEnvelopeReceiverRepository {
	return &redEnvelopeReceiverRepo{db: db}
}

func (r *redEnvelopeReceiverRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.RedEnvelopeReceiver) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create red_envelope_receiver: %w", err)
	}
	return nil
}

func (r *redEnvelopeReceiverRepo) CreateManyTx(ctx context.Context, tx *gorm.DB, rows []*po.RedEnvelopeReceiver) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if len(rows) == 0 {
		return nil
	}
	if err := tx.WithContext(ctx).CreateInBatches(rows, 100).Error; err != nil {
		return fmt.Errorf("create red_envelope_receiver batch: %w", err)
	}
	return nil
}

func (r *redEnvelopeReceiverRepo) Contains(ctx context.Context, envelopeID uint64, uid uint64) (bool, error) {
	var count int64
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("red_envelope_receiver").Where("envelope_id=? AND receiver_uid=?", envelopeID, uid).Count(&count).Error; err != nil {
		return false, fmt.Errorf("check envelope receiver: %w", err)
	}
	return count == 1, nil
}
