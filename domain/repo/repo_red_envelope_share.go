package repo

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	dto "lark/pkg/proto/dto_red"
)

type RedEnvelopeShareRepository interface {
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.RedEnvelopeShare) error
	CreateManyTx(ctx context.Context, tx *gorm.DB, rows []*po.RedEnvelopeShare) error
	GetTx(ctx context.Context, tx *gorm.DB, envelopeID uint64, shareNo uint32) (*dto.RedEnvelopeShareState, error)
	ListTx(ctx context.Context, tx *gorm.DB, envelopeID uint64, afterShare uint32, limit int) ([]*dto.RedEnvelopeShareState, error)
}

type redEnvelopeShareRepo struct{ db *gorm.DB }

func NewRedEnvelopeShareRepository(db *gorm.DB) RedEnvelopeShareRepository {
	return &redEnvelopeShareRepo{db: db}
}

func (r *redEnvelopeShareRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.RedEnvelopeShare) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create red_envelope_share: %w", err)
	}
	return nil
}

func (r *redEnvelopeShareRepo) CreateManyTx(ctx context.Context, tx *gorm.DB, rows []*po.RedEnvelopeShare) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if len(rows) == 0 {
		return nil
	}
	if err := tx.WithContext(ctx).CreateInBatches(rows, 100).Error; err != nil {
		return fmt.Errorf("create red_envelope_share batch: %w", err)
	}
	return nil
}

func (r *redEnvelopeShareRepo) GetTx(ctx context.Context, tx *gorm.DB, envelopeID uint64, shareNo uint32) (*dto.RedEnvelopeShareState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.RedEnvelopeShareState
	if err := tx.WithContext(ctx).
		Table("red_envelope_share").
		Select("envelope_id,share_no,amount").
		Where("envelope_id=? AND share_no=?", envelopeID, shareNo).
		Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read envelope share: %w", err)
	}
	return &row, nil
}

func (r *redEnvelopeShareRepo) ListTx(ctx context.Context, tx *gorm.DB, envelopeID uint64, afterShare uint32, limit int) ([]*dto.RedEnvelopeShareState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var rows []*dto.RedEnvelopeShareState
	if err := tx.WithContext(ctx).
		Table("red_envelope_share").
		Select("envelope_id,share_no,amount").
		Where("envelope_id=? AND share_no>?", envelopeID, afterShare).
		Order("share_no ASC").
		Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list envelope shares: %w", err)
	}
	return rows, nil
}
