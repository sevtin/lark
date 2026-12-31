package repo

import (
	"context"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_wallet"
)

const walletColumns = "wallet_id,uid,asset_type,currency,balance,frozen_amount,status,ver"

type WalletRepository interface {
	Get(ctx context.Context, id uint64) (*dto.WalletState, error)
	GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletState, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.Wallet) error
	ByOwner(ctx context.Context, uid uint64, currency string) (*dto.WalletState, error)
	StoreBalanceTx(ctx context.Context, tx *gorm.DB, walletID uint64, version uint64, balance uint64, frozen uint64, now uint64) error
}

type walletRepo struct{ db *gorm.DB }

func NewWalletRepository(db *gorm.DB) WalletRepository { return &walletRepo{db: db} }

func (r *walletRepo) Get(ctx context.Context, id uint64) (*dto.WalletState, error) {
	var row dto.WalletState
	q := xmysql.UsePrimary(r.db).WithContext(ctx).Table("wallet").Select(walletColumns)
	if err := q.Where("wallet_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet: %w", err)
	}
	return &row, nil
}

func (r *walletRepo) GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.WalletState
	q := tx.WithContext(ctx).Table("wallet").Select(walletColumns)
	q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	if err := q.Where("wallet_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet: %w", err)
	}
	return &row, nil
}

func (r *walletRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.Wallet) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create wallet: %w", err)
	}
	return nil
}

func (r *walletRepo) ByOwner(ctx context.Context, uid uint64, currency string) (*dto.WalletState, error) {
	var row dto.WalletState
	if err := xmysql.UsePrimary(r.db).
		WithContext(ctx).
		Table("wallet").
		Select(walletColumns).
		Where("uid=? AND asset_type=? AND currency=?", uid, constant.WalletAssetCurrency, currency).
		Take(&row).Error; err != nil {
		return nil, fmt.Errorf("find owner wallet: %w", err)
	}
	return &row, nil
}

func (r *walletRepo) StoreBalanceTx(ctx context.Context, tx *gorm.DB, walletID uint64, version uint64, balance uint64, frozen uint64, now uint64) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	q := tx.WithContext(ctx).
		Table("wallet").
		Where("wallet_id=? AND ver=?", walletID, version).
		Updates(map[string]any{"balance": balance, "frozen_amount": frozen, "ver": version + 1, "updated_ts": now})
	if q.Error != nil {
		return fmt.Errorf("store wallet balance: %w", q.Error)
	}
	if q.RowsAffected != 1 {
		return fmt.Errorf("store wallet balance: %w", ErrWalletStateChanged)
	}
	return nil
}
