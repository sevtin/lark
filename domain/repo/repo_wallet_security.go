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

const walletSecurityColumns = "uid,pay_password_hash,password_ver"

type WalletSecurityRepository interface {
	Get(ctx context.Context, id uint64) (*dto.WalletSecurityState, error)
	GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletSecurityState, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.WalletSecurity) error
	LockSharedTx(ctx context.Context, tx *gorm.DB, uid uint64) (*dto.WalletSecurityState, error)
	SetPasswordTx(ctx context.Context, tx *gorm.DB, uid uint64, version uint64, hash string, now uint64) error
}

type walletSecurityRepo struct{ db *gorm.DB }

func NewWalletSecurityRepository(db *gorm.DB) WalletSecurityRepository {
	return &walletSecurityRepo{db: db}
}

func (r *walletSecurityRepo) Get(ctx context.Context, id uint64) (*dto.WalletSecurityState, error) {
	var row dto.WalletSecurityState
	q := xmysql.UsePrimary(r.db).WithContext(ctx).Table("wallet_security").Select(walletSecurityColumns)
	if err := q.Where("uid=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet_security: %w", err)
	}
	return &row, nil
}

func (r *walletSecurityRepo) GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletSecurityState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.WalletSecurityState
	q := tx.WithContext(ctx).Table("wallet_security").Select(walletSecurityColumns)
	q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	if err := q.Where("uid=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet_security: %w", err)
	}
	return &row, nil
}

func (r *walletSecurityRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.WalletSecurity) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create wallet_security: %w", err)
	}
	return nil
}

func (r *walletSecurityRepo) LockSharedTx(ctx context.Context, tx *gorm.DB, uid uint64) (*dto.WalletSecurityState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.WalletSecurityState
	if err := tx.WithContext(ctx).Table("wallet_security").Select(walletSecurityColumns).Clauses(clause.Locking{Strength: "SHARE"}).Where("uid=?", uid).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("lock payment credential: %w", err)
	}
	return &row, nil
}

func (r *walletSecurityRepo) SetPasswordTx(ctx context.Context, tx *gorm.DB, uid uint64, version uint64, hash string, now uint64) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	q := tx.WithContext(ctx).
		Table("wallet_security").
		Where("uid=? AND password_ver=?", uid, version).
		Updates(map[string]any{"pay_password_hash": hash, "password_ver": version + 1, "updated_ts": now})
	if q.Error != nil {
		return fmt.Errorf("set payment credential: %w", q.Error)
	}
	if q.RowsAffected != 1 {
		return fmt.Errorf("set payment credential: %w", ErrWalletStateChanged)
	}
	return nil
}
