package repo

import (
	"context"
	"fmt"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	dto "lark/pkg/proto/dto_friend"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type UserBlockRepository interface {
	FindBlockedTx(ctx context.Context, tx *gorm.DB, uid uint64, candidateUIDs []uint64) ([]uint64, error)
	FindSendingBlocks(ctx context.Context, uid uint64, candidateUIDs []uint64) ([]*dto.UserBlock, error)
	List(ctx context.Context, uid uint64, afterID uint64, limit int) ([]*dto.UserBlock, error)
	Get(ctx context.Context, uid uint64, blockedUID uint64) (*dto.UserBlock, error)
	GetTx(ctx context.Context, tx *gorm.DB, uid uint64, blockedUID uint64) (*dto.UserBlock, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.UserBlock) error
	UpdateTx(ctx context.Context, tx *gorm.DB, uid uint64, blockedUID uint64, values map[string]any) error
}
type userBlockRepo struct{ db *gorm.DB }

func NewUserBlockRepository(db *gorm.DB) UserBlockRepository { return &userBlockRepo{db: db} }

// FindBlockedTx 在好友同步事务内批量读取本人的有效黑名单，保持与列表版本一致。
func (r *userBlockRepo) FindBlockedTx(ctx context.Context, tx *gorm.DB, uid uint64, candidateUIDs []uint64) ([]uint64, error) {
	if tx == nil {
		return nil, fmt.Errorf("find blocked contacts: %w", xmysql.ErrNoTransaction)
	}
	var uids []uint64
	if len(candidateUIDs) == 0 {
		return uids, nil
	}
	if err := tx.WithContext(ctx).Table("user_block").
		Where("uid=? AND blocked_uid IN ? AND deleted_ts=0", uid, candidateUIDs).
		Pluck("blocked_uid", &uids).Error; err != nil {
		return nil, fmt.Errorf("find blocked contacts: %w", err)
	}
	return uids, nil
}

// FindSendingBlocks 从主库读取本人和候选接收方之间两个方向的有效黑名单，用于实时发送权限。
func (r *userBlockRepo) FindSendingBlocks(ctx context.Context, uid uint64, candidateUIDs []uint64) ([]*dto.UserBlock, error) {
	var rows []*dto.UserBlock
	if len(candidateUIDs) == 0 {
		return rows, nil
	}
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("user_block").Select("uid,blocked_uid").
		Where("deleted_ts=0 AND ((uid=? AND blocked_uid IN ?) OR (blocked_uid=? AND uid IN ?))", uid, candidateUIDs, uid, candidateUIDs).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("find private sending blacklists: %w", err)
	}
	return rows, nil
}
func (r *userBlockRepo) Get(ctx context.Context, uid uint64, blockedUID uint64) (*dto.UserBlock, error) {
	var data dto.UserBlock
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("user_block").Select("block_id,uid,blocked_uid,created_ts,updated_ts,deleted_ts").Where("uid=? AND blocked_uid=?", uid, blockedUID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("get user_block: %w", err)
	}
	return &data, nil
}
func (r *userBlockRepo) GetTx(ctx context.Context, tx *gorm.DB, uid uint64, blockedUID uint64) (*dto.UserBlock, error) {
	if tx == nil {
		return nil, fmt.Errorf("lock user_block: %w", xmysql.ErrNoTransaction)
	}
	var data dto.UserBlock
	if err := tx.WithContext(ctx).Table("user_block").Select("deleted_ts").Clauses(clause.Locking{Strength: "UPDATE"}).Where("uid=? AND blocked_uid=?", uid, blockedUID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("lock user_block: %w", err)
	}
	return &data, nil
}
func (r *userBlockRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.UserBlock) error {
	if tx == nil {
		return fmt.Errorf("create user_block: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create user_block: %w", err)
	}
	return nil
}
func (r *userBlockRepo) UpdateTx(ctx context.Context, tx *gorm.DB, uid uint64, blockedUID uint64, values map[string]any) error {
	if tx == nil {
		return fmt.Errorf("update user_block: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Table("user_block").Where("uid=? AND blocked_uid=?", uid, blockedUID).Updates(values).Error; err != nil {
		return fmt.Errorf("update user_block: %w", err)
	}
	return nil
}

func (r *userBlockRepo) List(ctx context.Context, uid uint64, afterID uint64, limit int) ([]*dto.UserBlock, error) {
	var rows []*dto.UserBlock
	if err := r.db.WithContext(ctx).Table("user_block").Select("block_id,uid,blocked_uid,created_ts,updated_ts,deleted_ts").Where("uid=? AND deleted_ts=0 AND block_id>?", uid, afterID).Order("block_id").Limit(limit + 1).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list user blocks: %w", err)
	}
	return rows, nil
}
