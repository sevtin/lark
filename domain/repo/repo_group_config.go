package repo

import (
	"context"
	"fmt"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	dto "lark/pkg/proto/dto_group"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type GroupConfigRepository interface {
	SearchIDs(ctx context.Context, afterID uint64, limit int) ([]uint64, error)
	Get(ctx context.Context, convID uint64) (*dto.GroupConfig, error)
	GetTx(ctx context.Context, tx *gorm.DB, convID uint64) (*dto.GroupConfig, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.GroupConfig) error
	UpdateTx(ctx context.Context, tx *gorm.DB, convID uint64, values map[string]any) error
}
type groupConfigRepo struct{ db *gorm.DB }

func NewGroupConfigRepository(db *gorm.DB) GroupConfigRepository { return &groupConfigRepo{db: db} }
func (r *groupConfigRepo) Get(ctx context.Context, convID uint64) (*dto.GroupConfig, error) {
	var data dto.GroupConfig
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("group_config").Select("config_id,conv_id,join_policy,invite_policy,mention_all_policy,search_enabled,history_visible,member_limit,created_ts,updated_ts,deleted_ts").Where("conv_id=? AND deleted_ts=0", convID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("get group_config: %w", err)
	}
	return &data, nil
}
func (r *groupConfigRepo) GetTx(ctx context.Context, tx *gorm.DB, convID uint64) (*dto.GroupConfig, error) {
	if tx == nil {
		return nil, fmt.Errorf("lock group_config: %w", xmysql.ErrNoTransaction)
	}
	var data dto.GroupConfig
	if err := tx.WithContext(ctx).Table("group_config").Select("join_policy,invite_policy,mention_all_policy,history_visible,member_limit").Clauses(clause.Locking{Strength: "UPDATE"}).Where("conv_id=? AND deleted_ts=0", convID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("lock group_config: %w", err)
	}
	return &data, nil
}
func (r *groupConfigRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.GroupConfig) error {
	if tx == nil {
		return fmt.Errorf("create group_config: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create group_config: %w", err)
	}
	return nil
}
func (r *groupConfigRepo) UpdateTx(ctx context.Context, tx *gorm.DB, convID uint64, values map[string]any) error {
	if tx == nil {
		return fmt.Errorf("update group_config: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Table("group_config").Where("conv_id=? AND deleted_ts=0", convID).Updates(values).Error; err != nil {
		return fmt.Errorf("update group_config: %w", err)
	}
	return nil
}

func (r *groupConfigRepo) SearchIDs(ctx context.Context, afterID uint64, limit int) ([]uint64, error) {
	var ids []uint64
	if err := r.db.WithContext(ctx).
		Table("group_config").
		Select("conv_id").
		Where("search_enabled=1 AND deleted_ts=0 AND conv_id>?", afterID).
		Order("conv_id").Limit(limit).
		Scan(&ids).Error; err != nil {
		return nil, fmt.Errorf("query searchable group ids: %w", err)
	}
	return ids, nil
}
