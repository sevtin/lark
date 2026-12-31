package repo

import (
	"context"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	dto "lark/pkg/proto/dto_group"
)

type ConversationSyncClockRepository interface {
	Read(ctx context.Context) (*dto.ConversationSyncPosition, error)
	LockTx(ctx context.Context, tx *gorm.DB) (*dto.ConversationSyncPosition, error)
	AdvanceTx(ctx context.Context, tx *gorm.DB, revision uint64) error
}
type conversationSyncClockRepository struct{ db *gorm.DB }

func NewConversationSyncClockRepository(db *gorm.DB) ConversationSyncClockRepository {
	return &conversationSyncClockRepository{db: db}
}
func (r *conversationSyncClockRepository) Read(ctx context.Context) (*dto.ConversationSyncPosition, error) {
	row := new(dto.ConversationSyncPosition)
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Model(&po.ConversationSyncClock{}).Select("state_id,revision").Where("id=1").Take(row).Error; err != nil {
		return nil, fmt.Errorf("read sync index position: %w", err)
	}
	return row, nil
}
func (r *conversationSyncClockRepository) LockTx(ctx context.Context, tx *gorm.DB) (*dto.ConversationSyncPosition, error) {
	if tx == nil {
		return nil, fmt.Errorf("lock sync clock: %w", xmysql.ErrNoTransaction)
	}
	row := new(dto.ConversationSyncPosition)
	if err := tx.WithContext(ctx).Model(&po.ConversationSyncClock{}).Select("state_id,revision").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=1").Take(row).Error; err != nil {
		return nil, fmt.Errorf("lock sync index position: %w", err)
	}
	return row, nil
}
func (r *conversationSyncClockRepository) AdvanceTx(ctx context.Context, tx *gorm.DB, revision uint64) error {
	if tx == nil {
		return fmt.Errorf("advance sync clock: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Model(&po.ConversationSyncClock{}).Where("id=1").Update("revision", revision).Error; err != nil {
		return fmt.Errorf("advance sync clock: %w", err)
	}
	return nil
}
