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
	dto "lark/pkg/proto/dto_wallet"
)

const walletTransferColumns = "transfer_id,sender_uid,receiver_uid,sender_wallet_id,receiver_wallet_id,request_id,request_hash,conv_id,sender_platform,amount,remark,transfer_status,expires_ts,received_ts,refund_type,refund_requested_ts,refunded_ts,retry_count,next_retry_ts,created_ts,updated_ts"

type WalletTransferRepository interface {
	ReadTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletTransferState, error)
	List(ctx context.Context, uid uint64, beforeTime uint64, beforeID uint64, limit int) ([]*dto.TransferView, error)
	Candidates(ctx context.Context, returning bool, through uint64, afterTime uint64, afterID uint64, limit int) ([]*dto.ReturnCandidate, error)
	StoreRetryTx(ctx context.Context, tx *gorm.DB, id uint64, observedCount uint32, observedTime uint64, nextTime uint64, now uint64) (bool, error)
	Get(ctx context.Context, id uint64) (*dto.WalletTransferState, error)
	GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletTransferState, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.WalletTransfer) error
	ByRequest(ctx context.Context, uid uint64, requestID string) (*dto.WalletTransferState, error)
	UpdateTx(ctx context.Context, tx *gorm.DB, id uint64, expectedStatus uint32, values map[string]any) error
}

type walletTransferRepo struct{ db *gorm.DB }

func NewWalletTransferRepository(db *gorm.DB) WalletTransferRepository {
	return &walletTransferRepo{db: db}
}

func (r *walletTransferRepo) Get(ctx context.Context, id uint64) (*dto.WalletTransferState, error) {
	var row dto.WalletTransferState
	q := xmysql.UsePrimary(r.db).WithContext(ctx).Table("wallet_transfer").Select(walletTransferColumns)
	if err := q.Where("transfer_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet_transfer: %w", err)
	}
	return &row, nil
}

func (r *walletTransferRepo) GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletTransferState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.WalletTransferState
	q := tx.WithContext(ctx).Table("wallet_transfer").Select(walletTransferColumns)
	q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	if err := q.Where("transfer_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet_transfer: %w", err)
	}
	return &row, nil
}

func (r *walletTransferRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.WalletTransfer) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		var duplicate *mysql.MySQLError
		if errors.As(err, &duplicate) && duplicate.Number == 1062 && strings.Contains(duplicate.Message, "uniq_sender_request") {
			return fmt.Errorf("create wallet_transfer duplicate request: %w: %w", ErrWalletRequestConflict, err)
		}
		return fmt.Errorf("create wallet_transfer: %w", err)
	}
	return nil
}

func (r *walletTransferRepo) ByRequest(ctx context.Context, uid uint64, requestID string) (*dto.WalletTransferState, error) {
	var row dto.WalletTransferState
	if err := xmysql.UsePrimary(r.db).
		WithContext(ctx).
		Table("wallet_transfer").
		Select(walletTransferColumns).
		Where("sender_uid=? AND request_id=?", uid, requestID).
		Take(&row).Error; err != nil {
		return nil, fmt.Errorf("find wallet_transfer request: %w", err)
	}
	return &row, nil
}

func (r *walletTransferRepo) UpdateTx(ctx context.Context, tx *gorm.DB, id uint64, expectedStatus uint32, values map[string]any) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	q := tx.WithContext(ctx).Table("wallet_transfer").Where("transfer_id=? AND transfer_status=?", id, expectedStatus).Updates(values)
	if q.Error != nil {
		return fmt.Errorf("update wallet_transfer: %w", q.Error)
	}
	if q.RowsAffected != 1 {
		return fmt.Errorf("update wallet_transfer: %w", ErrWalletStateChanged)
	}
	return nil
}

func (r *walletTransferRepo) Candidates(ctx context.Context, returning bool, through uint64, afterTime uint64, afterID uint64, limit int) ([]*dto.ReturnCandidate, error) {
	due := "expires_ts"
	state := constant.TransferWaiting
	if returning {
		due = "next_retry_ts"
		state = constant.TransferReturning
	}
	var rows []*dto.ReturnCandidate
	q := xmysql.UsePrimary(r.db).
		WithContext(ctx).
		Table("wallet_transfer").
		Select("transfer_id AS biz_id,"+due+" AS due_ts").
		Where("transfer_status=? AND "+due+"<=? AND created_ts<=?", state, through, through)
	if afterID > 0 {
		q = q.Where("("+due+",transfer_id)>(?,?)", afterTime, afterID)
	}
	if err := q.Order(due + " ASC,transfer_id ASC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("scan wallet_transfer returns: %w", err)
	}
	return rows, nil
}

func (r *walletTransferRepo) StoreRetryTx(ctx context.Context, tx *gorm.DB, id uint64, observedCount uint32, observedTime uint64, nextTime uint64, now uint64) (bool, error) {
	if tx == nil {
		return false, xmysql.ErrNoTransaction
	}
	q := tx.WithContext(ctx).
		Table("wallet_transfer").
		Where("transfer_id=? AND transfer_status=? AND retry_count=? AND next_retry_ts=?", id, constant.TransferReturning, observedCount, observedTime).
		Updates(map[string]any{"retry_count": observedCount + 1, "next_retry_ts": nextTime, "updated_ts": now})
	if q.Error != nil {
		return false, fmt.Errorf("schedule wallet_transfer retry: %w", q.Error)
	}
	return q.RowsAffected == 1, nil
}

func (r *walletTransferRepo) List(ctx context.Context, uid uint64, beforeTime uint64, beforeID uint64, limit int) ([]*dto.TransferView, error) {
	var rows []*dto.TransferView
	q := xmysql.UsePrimary(r.db).
		WithContext(ctx).
		Table("wallet_transfer").
		Select("transfer_id,sender_uid,receiver_uid,conv_id,amount,remark,transfer_status,created_ts,expires_ts,received_ts,refund_type,refund_requested_ts,refunded_ts").
		Where("(sender_uid=? OR receiver_uid=?)", uid, uid)
	if beforeID > 0 {
		q = q.Where("(created_ts,transfer_id)<(?,?)", beforeTime, beforeID)
	}
	if err := q.Order("created_ts DESC,transfer_id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list wallet_transfer: %w", err)
	}
	return rows, nil
}

func (r *walletTransferRepo) ReadTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletTransferState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.WalletTransferState
	if err := tx.WithContext(ctx).Table("wallet_transfer").Select(walletTransferColumns).Where("transfer_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet_transfer snapshot: %w", err)
	}
	return &row, nil
}
