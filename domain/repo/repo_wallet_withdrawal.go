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
	dto "lark/pkg/proto/dto_wallet"
)

const walletWithdrawalColumns = "withdrawal_id,uid,wallet_id,request_id,request_hash,amount,created_ts"

type WalletWithdrawalRepository interface {
	SetCreatedTx(ctx context.Context, tx *gorm.DB, id uint64, now uint64) error
	List(ctx context.Context, uid uint64, beforeTime uint64, beforeID uint64, limit int) ([]*dto.WithdrawalView, error)
	Get(ctx context.Context, id uint64) (*dto.WalletWithdrawalState, error)
	GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletWithdrawalState, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.WalletWithdrawal) error
	ByRequest(ctx context.Context, uid uint64, requestID string) (*dto.WalletWithdrawalState, error)
}

type walletWithdrawalRepo struct{ db *gorm.DB }

func NewWalletWithdrawalRepository(db *gorm.DB) WalletWithdrawalRepository {
	return &walletWithdrawalRepo{db: db}
}

func (r *walletWithdrawalRepo) Get(ctx context.Context, id uint64) (*dto.WalletWithdrawalState, error) {
	var row dto.WalletWithdrawalState
	q := xmysql.UsePrimary(r.db).WithContext(ctx).Table("wallet_withdrawal").Select(walletWithdrawalColumns)
	if err := q.Where("withdrawal_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet_withdrawal: %w", err)
	}
	return &row, nil
}

func (r *walletWithdrawalRepo) GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletWithdrawalState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.WalletWithdrawalState
	q := tx.WithContext(ctx).Table("wallet_withdrawal").Select(walletWithdrawalColumns)
	q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	if err := q.Where("withdrawal_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet_withdrawal: %w", err)
	}
	return &row, nil
}

func (r *walletWithdrawalRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.WalletWithdrawal) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		var duplicate *mysql.MySQLError
		if errors.As(err, &duplicate) && duplicate.Number == 1062 && strings.Contains(duplicate.Message, "uniq_uid_request") {
			return fmt.Errorf("create wallet_withdrawal duplicate request: %w: %w", ErrWalletRequestConflict, err)
		}
		return fmt.Errorf("create wallet_withdrawal: %w", err)
	}
	return nil
}

func (r *walletWithdrawalRepo) ByRequest(ctx context.Context, uid uint64, requestID string) (*dto.WalletWithdrawalState, error) {
	var row dto.WalletWithdrawalState
	if err := xmysql.UsePrimary(r.db).
		WithContext(ctx).
		Table("wallet_withdrawal").
		Select(walletWithdrawalColumns).
		Where("uid=? AND request_id=?", uid, requestID).
		Take(&row).Error; err != nil {
		return nil, fmt.Errorf("find wallet_withdrawal request: %w", err)
	}
	return &row, nil
}

func (r *walletWithdrawalRepo) List(ctx context.Context, uid uint64, beforeTime uint64, beforeID uint64, limit int) ([]*dto.WithdrawalView, error) {
	var rows []*dto.WithdrawalView
	q := xmysql.UsePrimary(r.db).WithContext(ctx).Table("wallet_withdrawal").Select("withdrawal_id,amount,created_ts").Where("uid=?", uid)
	if beforeID > 0 {
		q = q.Where("(created_ts,withdrawal_id)<(?,?)", beforeTime, beforeID)
	}
	if err := q.Order("created_ts DESC,withdrawal_id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list wallet_withdrawal: %w", err)
	}
	return rows, nil
}

func (r *walletWithdrawalRepo) SetCreatedTx(ctx context.Context, tx *gorm.DB, id uint64, now uint64) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Table("wallet_withdrawal").Where("withdrawal_id=?", id).Update("created_ts", now).Error; err != nil {
		return fmt.Errorf("record withdrawal time: %w", err)
	}
	return nil
}
