package repo

import (
	"context"
	"fmt"
	dto "lark/pkg/proto/dto_msg"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
)

type MessageCommitHeadRepository interface {
	LockManyTx(ctx context.Context, tx *gorm.DB, convIDs []uint64) ([]*po.MessageCommitHead, error)
	AdvanceManyTx(ctx context.Context, tx *gorm.DB, heads []*po.MessageCommitHead) error
	FindPositions(ctx context.Context, convIDs []uint64) ([]*dto.CommitPosition, error)
	CommittedSeq(ctx context.Context, convID uint64) (uint64, error)
	LockTx(ctx context.Context, tx *gorm.DB, convID uint64) (*po.MessageCommitHead, error)
	AdvanceTx(ctx context.Context, tx *gorm.DB, head *po.MessageCommitHead, eventSeq uint64) error
}
type messageCommitHeadRepository struct{ db *gorm.DB }

func NewMessageCommitHeadRepository(db *gorm.DB) MessageCommitHeadRepository {
	return &messageCommitHeadRepository{db: db}
}

// CommittedSeq returns zero for a conversation without any committed messages.
func (r *messageCommitHeadRepository) CommittedSeq(ctx context.Context, convID uint64) (uint64, error) {
	var seq uint64
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).
		Table("message_commit_head").
		Select("msg_seq").
		Where("conv_id=?", convID).
		Scan(&seq).Error; err != nil {
		return 0, fmt.Errorf("query committed message sequence: %w", err)
	}
	return seq, nil
}
func (r *messageCommitHeadRepository) LockTx(ctx context.Context, tx *gorm.DB, convID uint64) (*po.MessageCommitHead, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Select("conv_id").Clauses(clause.OnConflict{DoNothing: true}).Create(&po.MessageCommitHead{ConvId: convID}).Error; err != nil {
		return nil, fmt.Errorf("ensure message head: %w", err)
	}
	var data po.MessageCommitHead
	if err := tx.WithContext(ctx).Select("conv_id,msg_seq,event_seq,total_msg_count,preview_msg_seq,preview_visible_from_seq,preview_srv_ts").Clauses(clause.Locking{Strength: "UPDATE"}).Where("conv_id=?", convID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("lock message head: %w", err)
	}
	return &data, nil
}
func (r *messageCommitHeadRepository) AdvanceTx(ctx context.Context, tx *gorm.DB, head *po.MessageCommitHead, eventSeq uint64) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	values := map[string]any{
		"msg_seq":                  gorm.Expr("GREATEST(msg_seq,?)", head.MsgSeq),
		"event_seq":                eventSeq,
		"total_msg_count":          head.TotalMsgCount,
		"preview_msg_seq":          head.PreviewMsgSeq,
		"preview_visible_from_seq": head.PreviewVisibleFromSeq,
		"preview_srv_ts":           head.PreviewSrvTs,
	}
	if err := tx.WithContext(ctx).Table("message_commit_head").Where("conv_id=?", head.ConvId).Updates(values).Error; err != nil {
		return fmt.Errorf("advance message head: %w", err)
	}
	return nil
}

func (r *messageCommitHeadRepository) FindPositions(ctx context.Context, convIDs []uint64) ([]*dto.CommitPosition, error) {
	var rows []*dto.CommitPosition
	if len(convIDs) == 0 {
		return rows, nil
	}
	if err := r.db.WithContext(ctx).Table("message_commit_head").Select("conv_id,msg_seq,event_seq,total_msg_count").Where("conv_id IN ?", convIDs).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query message_commit_head list positions: %w", err)
	}
	return rows, nil
}

// LockManyTx 按conv_id顺序创建并锁定，所有批量写入使用相同顺序避免交叉死锁。
func (r *messageCommitHeadRepository) LockManyTx(ctx context.Context, tx *gorm.DB, convIDs []uint64) ([]*po.MessageCommitHead, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	ids := slices.Clone(convIDs)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		return nil, nil
	}
	ensure := make([]*po.MessageCommitHead, 0, len(ids))
	for _, id := range ids {
		ensure = append(ensure, &po.MessageCommitHead{ConvId: id})
	}
	if err := tx.WithContext(ctx).Select("conv_id").Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(ensure, messageWriteBatchSize).Error; err != nil {
		return nil, fmt.Errorf("ensure batch message heads: %w", err)
	}
	var rows []*po.MessageCommitHead
	if err := tx.WithContext(ctx).Select("conv_id,msg_seq,event_seq,total_msg_count,preview_msg_seq,preview_visible_from_seq,preview_srv_ts").Where("conv_id IN ?", ids).Order("conv_id").Clauses(clause.Locking{Strength: "UPDATE"}).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("lock batch message heads: %w", err)
	}
	if len(rows) != len(ids) {
		return nil, fmt.Errorf("missing batch message heads")
	}
	return rows, nil
}

// AdvanceManyTx 只接收已持有提交水位锁的行，整批写入消息、计数和摘要水位。
func (r *messageCommitHeadRepository) AdvanceManyTx(ctx context.Context, tx *gorm.DB, heads []*po.MessageCommitHead) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if len(heads) == 0 {
		return nil
	}
	columns := []string{"msg_seq", "event_seq", "total_msg_count", "preview_msg_seq", "preview_visible_from_seq", "preview_srv_ts"}
	if err := tx.WithContext(ctx).Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns(columns)}).CreateInBatches(heads, messageWriteBatchSize).Error; err != nil {
		return fmt.Errorf("advance batch message heads: %w", err)
	}
	return nil
}
