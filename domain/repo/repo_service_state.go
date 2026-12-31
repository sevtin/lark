package repo

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
)

type ServiceStateRepository interface {
	Epoch(ctx context.Context) (string, error)
	EpochTx(ctx context.Context, tx *gorm.DB) (string, error)
}
type serviceStateRepository struct{ db *gorm.DB }

func NewServiceStateRepository(db *gorm.DB) ServiceStateRepository {
	return &serviceStateRepository{db: db}
}
func (r *serviceStateRepository) Epoch(ctx context.Context) (string, error) {
	var epochs []string
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Model(&po.ServiceState{}).Where("id=1").Limit(1).Pluck("epoch", &epochs).Error; err != nil {
		return "", fmt.Errorf("query service data epoch: %w", err)
	}
	if len(epochs) == 0 {
		return "", fmt.Errorf("service data epoch is uninitialized: %w", ErrNotFound)
	}
	return epochs[0], nil
}

// EpochTx reads the execution fence using the caller's existing transaction.
// Taking another pool connection here can deadlock when all connections hold transactions.
func (r *serviceStateRepository) EpochTx(ctx context.Context, tx *gorm.DB) (string, error) {
	if tx == nil {
		return "", xmysql.ErrNoTransaction
	}
	var epochs []string
	if err := tx.WithContext(ctx).Model(&po.ServiceState{}).Where("id=1").Limit(1).Pluck("epoch", &epochs).Error; err != nil {
		return "", fmt.Errorf("query transactional service data epoch: %w", err)
	}
	if len(epochs) == 0 {
		return "", fmt.Errorf("transactional service data epoch is uninitialized: %w", ErrNotFound)
	}
	return epochs[0], nil
}
