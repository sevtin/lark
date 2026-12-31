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

const walletFlowColumns = "flow_id,wallet_id,biz_type,biz_id,entry_type,balance_delta,frozen_delta,balance_before,balance_after,frozen_before,frozen_after,wallet_ver,description,created_ts"

type WalletFlowRepository interface {
	List(ctx context.Context, uid uint64, beforeTime uint64, beforeID uint64, limit int) ([]*dto.FlowView, error)
	Get(ctx context.Context, id uint64) (*dto.WalletFlowState, error)
	GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletFlowState, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.WalletFlow) error
}

type walletFlowRepo struct{ db *gorm.DB }

func NewWalletFlowRepository(db *gorm.DB) WalletFlowRepository { return &walletFlowRepo{db: db} }

func (r *walletFlowRepo) Get(ctx context.Context, id uint64) (*dto.WalletFlowState, error) {
	var row dto.WalletFlowState
	q := xmysql.UsePrimary(r.db).WithContext(ctx).Table("wallet_flow").Select(walletFlowColumns)
	if err := q.Where("flow_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet_flow: %w", err)
	}
	return &row, nil
}

func (r *walletFlowRepo) GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletFlowState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.WalletFlowState
	q := tx.WithContext(ctx).Table("wallet_flow").Select(walletFlowColumns)
	q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	if err := q.Where("flow_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet_flow: %w", err)
	}
	return &row, nil
}

func (r *walletFlowRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.WalletFlow) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create wallet_flow: %w", err)
	}
	return nil
}

func (r *walletFlowRepo) List(ctx context.Context, uid uint64, beforeTime uint64, beforeID uint64, limit int) ([]*dto.FlowView, error) {
	var rows []*dto.FlowView
	q := xmysql.UsePrimary(r.db).
		WithContext(ctx).
		Table("wallet_flow").
		Select("flow_id,wallet_id,biz_type,biz_id,entry_type,balance_delta,balance_before,balance_after,wallet_ver,created_ts").
		Where("wallet_id=?", uid)
	if beforeID > 0 {
		q = q.Where("(created_ts,flow_id)<(?,?)", beforeTime, beforeID)
	}
	if err := q.Order("created_ts DESC,flow_id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list wallet_flow: %w", err)
	}
	return rows, nil
}
