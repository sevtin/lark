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

type UserProfileRepository interface {
	GetPublic(ctx context.Context, uid int64) (*dto_user.PublicProfile, error)
	SenderDisplay(ctx context.Context, uid int64) (*dto_user.UserDisplay, error)
	FindDisplay(ctx context.Context, uids []int64) ([]*dto_user.UserDisplay, error)
	CreateTx(ctx context.Context, tx *gorm.DB, profile *po.UserProfile) error
	Get(ctx context.Context, uid int64) (*dto_user.UserProfile, error)
	Update(ctx context.Context, uid int64, values map[string]any) error
	UpdateTx(ctx context.Context, tx *gorm.DB, uid int64, values map[string]any) error
	DeleteTx(ctx context.Context, tx *gorm.DB, uid int64, now int64) error
}

func (r *userProfileRepository) GetPublic(ctx context.Context, uid int64) (*dto_user.PublicProfile, error) {
	result := new(dto_user.PublicProfile)
	err := r.db.WithContext(ctx).Model(&po.UserProfile{}).
		Select("uid", "nickname", "bio", "gender", "COALESCE(DATE_FORMAT(birth_date, '%Y-%m-%d'), '') AS birth_date", "city_id", "avatar_small").
		Where("uid=? AND deleted_ts=0", uid).Take(result).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("get public user profile: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("get public user profile: %w", err)
	}
	return result, nil
}

type userProfileRepository struct {
	db *gorm.DB
}

func NewUserProfileRepository(db *gorm.DB) UserProfileRepository {
	return &userProfileRepository{db: db}
}

func (r *userProfileRepository) CreateTx(ctx context.Context, tx *gorm.DB, profile *po.UserProfile) error {
	if tx == nil {
		return fmt.Errorf("create user profile requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	err := tx.WithContext(ctx).Create(profile).Error
	if err != nil {
		return fmt.Errorf("create user profile: %w", err)
	}
	return nil
}

func (r *userProfileRepository) Get(ctx context.Context, uid int64) (*dto_user.UserProfile, error) {
	result := new(dto_user.UserProfile)
	err := r.db.WithContext(ctx).Model(&po.UserProfile{}).
		Select("uid", "nickname", "bio", "first_name", "last_name", "gender",
			"COALESCE(DATE_FORMAT(birth_date, '%Y-%m-%d'), '') AS birth_date",
			"city_id", "timezone", "avatar_small", "avatar_medium", "avatar_large").
		Where("uid = ? AND deleted_ts = 0", uid).Take(result).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("get user profile: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("get user profile: %w", err)
	}
	return result, nil
}

func (r *userProfileRepository) Update(ctx context.Context, uid int64, values map[string]any) error {
	err := r.db.WithContext(ctx).Model(&po.UserProfile{}).
		Where("uid = ? AND deleted_ts = 0", uid).Updates(values).Error
	if err != nil {
		return fmt.Errorf("update user profile: %w", err)
	}
	return nil
}

func (r *userProfileRepository) UpdateTx(ctx context.Context, tx *gorm.DB, uid int64, values map[string]any) error {
	if tx == nil {
		return fmt.Errorf("update user profile requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	err := tx.WithContext(ctx).Model(&po.UserProfile{}).
		Where("uid = ? AND deleted_ts = 0", uid).Updates(values).Error
	if err != nil {
		return fmt.Errorf("update user profile: %w", err)
	}
	return nil
}

func (r *userProfileRepository) DeleteTx(ctx context.Context, tx *gorm.DB, uid, now int64) error {
	if err := r.UpdateTx(ctx, tx, uid, map[string]any{"deleted_ts": now, "updated_ts": now}); err != nil {
		return fmt.Errorf("delete user profile: %w", err)
	}
	return nil
}

// FindDisplay 按页批量读取公开展示字段；不存在或注销的资料不返回。
func (r *userProfileRepository) FindDisplay(ctx context.Context, uids []int64) ([]*dto_user.UserDisplay, error) {
	rows := make([]*dto_user.UserDisplay, 0)
	if len(uids) == 0 {
		return rows, nil
	}
	if err := r.db.WithContext(ctx).Model(&po.UserProfile{}).
		Select("uid", "nickname", "avatar_small").
		Where("uid IN ? AND deleted_ts = 0", uids).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("find user display profiles: %w", err)
	}
	return rows, nil
}

// SenderDisplay 只读取发送时的昵称和头像，优先使用小图。
func (r *userProfileRepository) SenderDisplay(ctx context.Context, uid int64) (*dto_user.UserDisplay, error) {
	var row dto_user.UserDisplay
	err := r.db.WithContext(ctx).Model(&po.UserProfile{}).
		Select("uid, nickname, COALESCE(NULLIF(avatar_small,''), NULLIF(avatar_medium,''), avatar_large) AS avatar_small").
		Where("uid=? AND deleted_ts=0", uid).Take(&row).Error
	if err != nil {
		return nil, fmt.Errorf("query sender display: %w", err)
	}
	return &row, nil
}
