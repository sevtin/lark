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

const walletPaymentColumns = "payment_id,order_id,request_id,pay_channel,merchant_id,channel_trade_no,currency,amount,paid_amount,status,channel_status,paid_ts,notified_ts,next_query_ts,created_ts,updated_ts"

type WalletPaymentRepository interface {
	Get(ctx context.Context, id uint64) (*dto.WalletPaymentState, error)
	GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletPaymentState, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.WalletPayment) error
	UpdateTx(ctx context.Context, tx *gorm.DB, id uint64, expectedStatus uint32, values map[string]any) error
}

type walletPaymentRepo struct{ db *gorm.DB }

func NewWalletPaymentRepository(db *gorm.DB) WalletPaymentRepository {
	return &walletPaymentRepo{db: db}
}

func (r *walletPaymentRepo) Get(ctx context.Context, id uint64) (*dto.WalletPaymentState, error) {
	var row dto.WalletPaymentState
	q := xmysql.UsePrimary(r.db).WithContext(ctx).Table("wallet_payment").Select(walletPaymentColumns)
	if err := q.Where("payment_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet_payment: %w", err)
	}
	return &row, nil
}

func (r *walletPaymentRepo) GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletPaymentState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.WalletPaymentState
	q := tx.WithContext(ctx).Table("wallet_payment").Select(walletPaymentColumns)
	q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	if err := q.Where("payment_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet_payment: %w", err)
	}
	return &row, nil
}

func (r *walletPaymentRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.WalletPayment) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create wallet_payment: %w", err)
	}
	return nil
}

func (r *walletPaymentRepo) UpdateTx(ctx context.Context, tx *gorm.DB, id uint64, expectedStatus uint32, values map[string]any) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	q := tx.WithContext(ctx).Table("wallet_payment").Where("payment_id=? AND status=?", id, expectedStatus).Updates(values)
	if q.Error != nil {
		return fmt.Errorf("update wallet_payment: %w", q.Error)
	}
	if q.RowsAffected != 1 {
		return fmt.Errorf("update wallet_payment: %w", ErrWalletStateChanged)
	}
	return nil
}
