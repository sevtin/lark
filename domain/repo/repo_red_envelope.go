package repo

import (
	"context"
	"errors"
	"fmt"
	"strings"

	mysql "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_red"
	"lark/pkg/proto/dto_wallet"
)

const redEnvelopeColumns = "envelope_id,sender_uid,sender_wallet_id,request_id,request_hash,conv_id,sender_platform,envelope_type,receiver_type,total_amount,total_count,remaining_amount,remaining_count,refunded_amount,refunded_count,wishing,status,expires_ts,retry_count,next_retry_ts,paid_ts,finished_ts,created_ts,updated_ts"

type RedEnvelopeRepository interface {
	Active(ctx context.Context, afterTime uint64, afterID uint64, through uint64, validity uint64, limit int) ([]*dto_wallet.ReturnCandidate, error)
	Sent(ctx context.Context, uid uint64, beforeTime uint64, beforeID uint64, limit int) ([]*dto.EnvelopeView, error)
	ReadTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.RedEnvelopeState, error)
	Candidates(ctx context.Context, returning bool, through uint64, afterTime uint64, afterID uint64, limit int) ([]*dto_wallet.ReturnCandidate, error)
	StoreRetryTx(ctx context.Context, tx *gorm.DB, id uint64, observedCount uint32, observedTime uint64, nextTime uint64, now uint64) (bool, error)
	Get(ctx context.Context, id uint64) (*dto.RedEnvelopeState, error)
	GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.RedEnvelopeState, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.RedEnvelope) error
	ByRequest(ctx context.Context, uid uint64, requestID string) (*dto.RedEnvelopeState, error)
	UpdateTx(ctx context.Context, tx *gorm.DB, id uint64, expectedStatus uint32, values map[string]any) error
}

type redEnvelopeRepo struct{ db *gorm.DB }

func NewRedEnvelopeRepository(db *gorm.DB) RedEnvelopeRepository { return &redEnvelopeRepo{db: db} }

func (r *redEnvelopeRepo) Get(ctx context.Context, id uint64) (*dto.RedEnvelopeState, error) {
	var row dto.RedEnvelopeState
	q := xmysql.UsePrimary(r.db).WithContext(ctx).Table("red_envelope").Select(redEnvelopeColumns)
	if err := q.Where("envelope_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read red_envelope: %w", err)
	}
	return &row, nil
}

func (r *redEnvelopeRepo) GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.RedEnvelopeState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.RedEnvelopeState
	q := tx.WithContext(ctx).Table("red_envelope").Select(redEnvelopeColumns)
	q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	if err := q.Where("envelope_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read red_envelope: %w", err)
	}
	return &row, nil
}

func (r *redEnvelopeRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.RedEnvelope) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		var duplicate *mysql.MySQLError
		if errors.As(err, &duplicate) && duplicate.Number == 1062 && strings.Contains(duplicate.Message, "uniq_sender_request") {
			return fmt.Errorf("create red_envelope duplicate request: %w: %w", ErrWalletRequestConflict, err)
		}
		return fmt.Errorf("create red_envelope: %w", err)
	}
	return nil
}

func (r *redEnvelopeRepo) ByRequest(ctx context.Context, uid uint64, requestID string) (*dto.RedEnvelopeState, error) {
	var row dto.RedEnvelopeState
	if err := xmysql.UsePrimary(r.db).
		WithContext(ctx).
		Table("red_envelope").
		Select(redEnvelopeColumns).
		Where("sender_uid=? AND request_id=?", uid, requestID).
		Take(&row).Error; err != nil {
		return nil, fmt.Errorf("find red_envelope request: %w", err)
	}
	return &row, nil
}

func (r *redEnvelopeRepo) UpdateTx(ctx context.Context, tx *gorm.DB, id uint64, expectedStatus uint32, values map[string]any) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	q := tx.WithContext(ctx).Table("red_envelope").Where("envelope_id=? AND status=?", id, expectedStatus).Updates(values)
	if q.Error != nil {
		return fmt.Errorf("update red_envelope: %w", q.Error)
	}
	if q.RowsAffected != 1 {
		return fmt.Errorf("update red_envelope: %w", ErrWalletStateChanged)
	}
	return nil
}

func (r *redEnvelopeRepo) Candidates(ctx context.Context, returning bool, through uint64, afterTime uint64, afterID uint64, limit int) ([]*dto_wallet.ReturnCandidate, error) {
	due := "expires_ts"
	state := constant.EnvelopeAvailable
	if returning {
		due = "next_retry_ts"
		state = constant.EnvelopeReturning
	}
	var rows []*dto_wallet.ReturnCandidate
	q := xmysql.UsePrimary(r.db).
		WithContext(ctx).
		Table("red_envelope").
		Select("envelope_id AS biz_id,"+due+" AS due_ts").
		Where("status=? AND "+due+"<=? AND created_ts<=?", state, through, through)
	if afterID > 0 {
		q = q.Where("("+due+",envelope_id)>(?,?)", afterTime, afterID)
	}
	if err := q.Order(due + " ASC,envelope_id ASC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("scan red_envelope returns: %w", err)
	}
	return rows, nil
}

func (r *redEnvelopeRepo) StoreRetryTx(ctx context.Context, tx *gorm.DB, id uint64, observedCount uint32, observedTime uint64, nextTime uint64, now uint64) (bool, error) {
	if tx == nil {
		return false, xmysql.ErrNoTransaction
	}
	q := tx.WithContext(ctx).
		Table("red_envelope").
		Where("envelope_id=? AND status=? AND retry_count=? AND next_retry_ts=?", id, constant.EnvelopeReturning, observedCount, observedTime).
		Updates(map[string]any{"retry_count": observedCount + 1, "next_retry_ts": nextTime, "updated_ts": now})
	if q.Error != nil {
		return false, fmt.Errorf("schedule red_envelope retry: %w", q.Error)
	}
	return q.RowsAffected == 1, nil
}

func (r *redEnvelopeRepo) ReadTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.RedEnvelopeState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.RedEnvelopeState
	if err := tx.WithContext(ctx).Table("red_envelope").Select(redEnvelopeColumns).Where("envelope_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read red_envelope snapshot: %w", err)
	}
	return &row, nil
}

func (r *redEnvelopeRepo) Active(ctx context.Context, afterTime uint64, afterID uint64, through uint64, validity uint64, limit int) ([]*dto_wallet.ReturnCandidate, error) {
	var rows []*dto_wallet.ReturnCandidate
	q := xmysql.UsePrimary(r.db).
		WithContext(ctx).
		Table("red_envelope").
		Select("envelope_id AS biz_id,expires_ts AS due_ts").
		Where("status=? AND expires_ts>? AND expires_ts<=?", constant.EnvelopeAvailable, through, through+validity)
	if afterID > 0 {
		q = q.Where("(expires_ts,envelope_id)>(?,?)", afterTime, afterID)
	}
	if err := q.Order("expires_ts ASC,envelope_id ASC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("scan active envelopes: %w", err)
	}
	return rows, nil
}

func (r *redEnvelopeRepo) Sent(ctx context.Context, uid uint64, beforeTime uint64, beforeID uint64, limit int) ([]*dto.EnvelopeView, error) {
	var rows []*dto.EnvelopeView
	q := xmysql.UsePrimary(r.db).
		WithContext(ctx).
		Table("red_envelope").
		Select("envelope_id,sender_uid,conv_id,envelope_type,receiver_type,total_count,wishing,status,paid_ts,expires_ts,total_amount,remaining_amount,remaining_count,refunded_amount,refunded_count,finished_ts,created_ts").
		Where("sender_uid=?", uid)
	if beforeID > 0 {
		q = q.Where("(created_ts,envelope_id)<(?,?)", beforeTime, beforeID)
	}
	if err := q.Order("created_ts DESC,envelope_id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list sent envelopes: %w", err)
	}
	return rows, nil
}
