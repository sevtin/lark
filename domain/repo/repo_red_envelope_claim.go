package repo

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	dto "lark/pkg/proto/dto_red"
)

type RedEnvelopeClaimRepository interface {
	ClaimedSharesTx(ctx context.Context, tx *gorm.DB, envelopeID uint64) ([]uint32, error)
	ReadUserTx(ctx context.Context, tx *gorm.DB, envelopeID uint64, uid uint64) (*dto.RedEnvelopeClaimState, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.RedEnvelopeClaim) error
	ByUser(ctx context.Context, envelopeID uint64, uid uint64) (*dto.RedEnvelopeClaimState, error)
	ByUserTx(ctx context.Context, tx *gorm.DB, envelopeID uint64, uid uint64) (*dto.RedEnvelopeClaimState, error)
	ByShareTx(ctx context.Context, tx *gorm.DB, envelopeID uint64, shareNo uint32) (*dto.RedEnvelopeClaimState, error)
	ListTx(ctx context.Context, tx *gorm.DB, envelopeID uint64, limit int) ([]*dto.ClaimView, error)
	Received(ctx context.Context, uid uint64, beforeTime uint64, beforeID uint64, limit int) ([]*dto.ClaimView, error)
}

type redEnvelopeClaimRepo struct{ db *gorm.DB }

func NewRedEnvelopeClaimRepository(db *gorm.DB) RedEnvelopeClaimRepository {
	return &redEnvelopeClaimRepo{db: db}
}

func (r *redEnvelopeClaimRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.RedEnvelopeClaim) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create red_envelope_claim: %w", err)
	}
	return nil
}

func (r *redEnvelopeClaimRepo) ByUser(ctx context.Context, envelopeID uint64, uid uint64) (*dto.RedEnvelopeClaimState, error) {
	var row dto.RedEnvelopeClaimState
	q := xmysql.UsePrimary(r.db).WithContext(ctx).Table("red_envelope_claim").Select("claim_id,envelope_id,share_no,receiver_uid,receiver_wallet_id,amount,claimed_ts")
	if err := q.Where("envelope_id=? AND receiver_uid=?", envelopeID, uid).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("find claim by user: %w", err)
	}
	return &row, nil
}

func (r *redEnvelopeClaimRepo) ByUserTx(ctx context.Context, tx *gorm.DB, envelopeID uint64, uid uint64) (*dto.RedEnvelopeClaimState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.RedEnvelopeClaimState
	q := tx.WithContext(ctx).Table("red_envelope_claim").Select("claim_id,envelope_id,share_no,receiver_uid,receiver_wallet_id,amount,claimed_ts")

	if err := q.Where("envelope_id=? AND receiver_uid=?", envelopeID, uid).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("find claim by user: %w", err)
	}
	return &row, nil
}

func (r *redEnvelopeClaimRepo) ByShareTx(ctx context.Context, tx *gorm.DB, envelopeID uint64, shareNo uint32) (*dto.RedEnvelopeClaimState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.RedEnvelopeClaimState
	q := tx.WithContext(ctx).Table("red_envelope_claim").Select("claim_id,envelope_id,share_no,receiver_uid,receiver_wallet_id,amount,claimed_ts")

	if err := q.Where("envelope_id=? AND share_no=?", envelopeID, shareNo).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("find claim by share: %w", err)
	}
	return &row, nil
}

func (r *redEnvelopeClaimRepo) ListTx(ctx context.Context, tx *gorm.DB, envelopeID uint64, limit int) ([]*dto.ClaimView, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var rows []*dto.ClaimView
	if err := tx.WithContext(ctx).
		Table("red_envelope_claim").
		Select("claim_id,envelope_id,receiver_uid,amount,claimed_ts").
		Where("envelope_id=?", envelopeID).
		Order("claimed_ts ASC,claim_id ASC").
		Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list envelope claims: %w", err)
	}
	return rows, nil
}

func (r *redEnvelopeClaimRepo) Received(ctx context.Context, uid uint64, beforeTime uint64, beforeID uint64, limit int) ([]*dto.ClaimView, error) {
	var rows []*dto.ClaimView
	q := xmysql.UsePrimary(r.db).WithContext(ctx).Table("red_envelope_claim").Select("claim_id,envelope_id,receiver_uid,amount,claimed_ts").Where("receiver_uid=?", uid)
	if beforeID > 0 {
		q = q.Where("(claimed_ts,claim_id)<(?,?)", beforeTime, beforeID)
	}
	if err := q.Order("claimed_ts DESC,claim_id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list received envelopes: %w", err)
	}
	return rows, nil
}

func (r *redEnvelopeClaimRepo) ReadUserTx(ctx context.Context, tx *gorm.DB, envelopeID uint64, uid uint64) (*dto.RedEnvelopeClaimState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.RedEnvelopeClaimState
	if err := tx.WithContext(ctx).
		Table("red_envelope_claim").
		Select("claim_id,envelope_id,share_no,receiver_uid,receiver_wallet_id,amount,claimed_ts").
		Where("envelope_id=? AND receiver_uid=?", envelopeID, uid).
		Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read own claim snapshot: %w", err)
	}
	return &row, nil
}

func (r *redEnvelopeClaimRepo) ClaimedSharesTx(ctx context.Context, tx *gorm.DB, envelopeID uint64) ([]uint32, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var shares []uint32
	if err := tx.WithContext(ctx).Table("red_envelope_claim").Where("envelope_id=?", envelopeID).Pluck("share_no", &shares).Error; err != nil {
		return nil, fmt.Errorf("read claimed share numbers: %w", err)
	}
	return shares, nil
}
