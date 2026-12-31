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

const walletOrderColumns = "order_id,uid,request_id,request_hash,order_type,wallet_id,currency,total_amount,discount_amount,payable_amount,paid_amount,paid_payment_id,refunded_amount,status,source_platform,gift_points,gift_growth,subject,remark,expires_ts,paid_ts,closed_ts,created_ts,updated_ts"

type WalletOrderRepository interface {
	List(ctx context.Context, uid uint64, beforeTime uint64, beforeID uint64, limit int) ([]*dto.RechargeView, error)
	Get(ctx context.Context, id uint64) (*dto.WalletOrderState, error)
	GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletOrderState, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.WalletOrder) error
	ByRequest(ctx context.Context, uid uint64, requestID string) (*dto.WalletOrderState, error)
	UpdateTx(ctx context.Context, tx *gorm.DB, id uint64, expectedStatus uint32, values map[string]any) error
}

type walletOrderRepo struct{ db *gorm.DB }

func NewWalletOrderRepository(db *gorm.DB) WalletOrderRepository { return &walletOrderRepo{db: db} }

func (r *walletOrderRepo) Get(ctx context.Context, id uint64) (*dto.WalletOrderState, error) {
	var row dto.WalletOrderState
	q := xmysql.UsePrimary(r.db).WithContext(ctx).Table("wallet_order").Select(walletOrderColumns)
	if err := q.Where("order_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet_order: %w", err)
	}
	return &row, nil
}

func (r *walletOrderRepo) GetTx(ctx context.Context, tx *gorm.DB, id uint64) (*dto.WalletOrderState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row dto.WalletOrderState
	q := tx.WithContext(ctx).Table("wallet_order").Select(walletOrderColumns)
	q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	if err := q.Where("order_id=?", id).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read wallet_order: %w", err)
	}
	return &row, nil
}

func (r *walletOrderRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.WalletOrder) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		var duplicate *mysql.MySQLError
		if errors.As(err, &duplicate) && duplicate.Number == 1062 && strings.Contains(duplicate.Message, "uniq_uid_request") {
			return fmt.Errorf("create wallet_order duplicate request: %w: %w", ErrWalletRequestConflict, err)
		}
		return fmt.Errorf("create wallet_order: %w", err)
	}
	return nil
}

func (r *walletOrderRepo) ByRequest(ctx context.Context, uid uint64, requestID string) (*dto.WalletOrderState, error) {
	var row dto.WalletOrderState
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("wallet_order").Select(walletOrderColumns).Where("uid=? AND request_id=?", uid, requestID).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("find wallet_order request: %w", err)
	}
	return &row, nil
}

func (r *walletOrderRepo) UpdateTx(ctx context.Context, tx *gorm.DB, id uint64, expectedStatus uint32, values map[string]any) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	q := tx.WithContext(ctx).Table("wallet_order").Where("order_id=? AND status=?", id, expectedStatus).Updates(values)
	if q.Error != nil {
		return fmt.Errorf("update wallet_order: %w", q.Error)
	}
	if q.RowsAffected != 1 {
		return fmt.Errorf("update wallet_order: %w", ErrWalletStateChanged)
	}
	return nil
}

func (r *walletOrderRepo) List(ctx context.Context, uid uint64, beforeTime uint64, beforeID uint64, limit int) ([]*dto.RechargeView, error) {
	var rows []*dto.RechargeView
	q := xmysql.UsePrimary(r.db).
		WithContext(ctx).
		Table("wallet_order").
		Select("order_id,payable_amount AS amount,status,created_ts").
		Where("uid=? AND order_type=?", uid, constant.WalletOrderRecharge)
	if beforeID > 0 {
		q = q.Where("(created_ts,order_id)<(?,?)", beforeTime, beforeID)
	}
	if err := q.Order("created_ts DESC,order_id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list wallet_order: %w", err)
	}
	return rows, nil
}
