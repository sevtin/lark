package repo

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/proto/dto_user"
)

type UserConfigRepository interface {
	CreateTx(ctx context.Context, tx *gorm.DB, cfg *po.UserConfig) error
	Get(ctx context.Context, uid int64) (*dto_user.UserConfig, error)
	SearchPolicy(ctx context.Context, uid int64) (*dto_user.UserSearchPolicy, error)
	Update(ctx context.Context, uid int64, values map[string]any) error
	UpdateTx(ctx context.Context, tx *gorm.DB, uid int64, values map[string]any) error
	DeleteTx(ctx context.Context, tx *gorm.DB, uid int64, now int64) error
}

type userConfigRepository struct {
	db *gorm.DB
}

func NewUserConfigRepository(db *gorm.DB) UserConfigRepository {
	return &userConfigRepository{db: db}
}

func (r *userConfigRepository) CreateTx(ctx context.Context, tx *gorm.DB, cfg *po.UserConfig) error {
	if tx == nil {
		return fmt.Errorf("create user config requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	err := tx.WithContext(ctx).Create(cfg).Error
	if err != nil {
		return fmt.Errorf("create user config: %w", err)
	}
	return nil
}

func (r *userConfigRepository) Get(ctx context.Context, uid int64) (*dto_user.UserConfig, error) {
	result := new(dto_user.UserConfig)
	err := r.db.WithContext(ctx).Model(&po.UserConfig{}).
		Select("friend_policy", "allow_phone_search", "allow_account_id_search", "notify_enabled", "notify_preview").
		Where("uid = ? AND deleted_ts = 0", uid).Take(result).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("get user config: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("get user config: %w", err)
	}
	return result, nil
}

func (r *userConfigRepository) SearchPolicy(ctx context.Context, uid int64) (*dto_user.UserSearchPolicy, error) {
	result := new(dto_user.UserSearchPolicy)
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Model(&po.UserConfig{}).
		Select("allow_phone_search", "allow_account_id_search").
		Where("uid = ? AND deleted_ts = 0", uid).Take(result).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("query user search policy: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("query user search policy: %w", err)
	}
	return result, nil
}

func (r *userConfigRepository) Update(ctx context.Context, uid int64, values map[string]any) error {
	err := r.db.WithContext(ctx).Model(&po.UserConfig{}).
		Where("uid = ? AND deleted_ts = 0", uid).Updates(values).Error
	if err != nil {
		return fmt.Errorf("update user config: %w", err)
	}
	return nil
}

func (r *userConfigRepository) UpdateTx(ctx context.Context, tx *gorm.DB, uid int64, values map[string]any) error {
	if tx == nil {
		return fmt.Errorf("update user config requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	err := tx.WithContext(ctx).Model(&po.UserConfig{}).
		Where("uid = ? AND deleted_ts = 0", uid).Updates(values).Error
	if err != nil {
		return fmt.Errorf("update user config: %w", err)
	}
	return nil
}

func (r *userConfigRepository) DeleteTx(ctx context.Context, tx *gorm.DB, uid, now int64) error {
	if err := r.UpdateTx(ctx, tx, uid, map[string]any{"deleted_ts": now, "updated_ts": now}); err != nil {
		return fmt.Errorf("delete user config: %w", err)
	}
	return nil
}
