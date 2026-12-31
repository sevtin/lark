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

type GroupNoticeRepository interface {
	Get(ctx context.Context, convID uint64) (*dto.GroupNotice, error)
	GetTx(ctx context.Context, tx *gorm.DB, convID uint64) (*dto.GroupNotice, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.GroupNotice) error
	UpdateTx(ctx context.Context, tx *gorm.DB, convID uint64, values map[string]any) error
}
type groupNoticeRepo struct{ db *gorm.DB }

func NewGroupNoticeRepository(db *gorm.DB) GroupNoticeRepository { return &groupNoticeRepo{db: db} }
func (r *groupNoticeRepo) Get(ctx context.Context, convID uint64) (*dto.GroupNotice, error) {
	var data dto.GroupNotice
	if err := r.db.WithContext(ctx).Table("group_notice").Select("notice_id,conv_id,content,publisher_uid,ver,created_ts,updated_ts,deleted_ts").Where("conv_id=? AND deleted_ts=0", convID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("get group_notice: %w", err)
	}
	return &data, nil
}
func (r *groupNoticeRepo) GetTx(ctx context.Context, tx *gorm.DB, convID uint64) (*dto.GroupNotice, error) {
	if tx == nil {
		return nil, fmt.Errorf("lock group_notice: %w", xmysql.ErrNoTransaction)
	}
	var data dto.GroupNotice
	if err := tx.WithContext(ctx).Table("group_notice").Select("notice_id,conv_id,content,publisher_uid,ver,created_ts,updated_ts,deleted_ts").Clauses(clause.Locking{Strength: "UPDATE"}).Where("conv_id=? AND deleted_ts=0", convID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("lock group_notice: %w", err)
	}
	return &data, nil
}
func (r *groupNoticeRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.GroupNotice) error {
	if tx == nil {
		return fmt.Errorf("create group_notice: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create group_notice: %w", err)
	}
	return nil
}
func (r *groupNoticeRepo) UpdateTx(ctx context.Context, tx *gorm.DB, convID uint64, values map[string]any) error {
	if tx == nil {
		return fmt.Errorf("update group_notice: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Table("group_notice").Where("conv_id=? AND deleted_ts=0", convID).Updates(values).Error; err != nil {
		return fmt.Errorf("update group_notice: %w", err)
	}
	return nil
}
