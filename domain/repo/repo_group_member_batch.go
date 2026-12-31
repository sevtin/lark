package repo

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
)

const (
	// groupMemberBatchWriteSize 限制每次批量插入的成员任务记录数。
	groupMemberBatchWriteSize = 100
	// groupMemberBatchClaimLimit 限制发布者单次领取的待发布成员任务数。
	groupMemberBatchClaimLimit = 100
	// groupMemberBatchLeaseDuration 规定成员任务领取后等待重新领取的时间。
	groupMemberBatchLeaseDuration = 30 * time.Second
)

type GroupMemberBatchRepository interface {
	CreateManyTx(ctx context.Context, tx *gorm.DB, rows []*po.GroupMemberBatch) error
	ClaimTx(ctx context.Context, tx *gorm.DB, now uint64) ([]*po.GroupMemberBatch, error)
	MarkPublished(ctx context.Context, batchID uint64, now uint64) error
	LockTx(ctx context.Context, tx *gorm.DB, batchID uint64) (*po.GroupMemberBatch, error)
	CompleteTx(ctx context.Context, tx *gorm.DB, batchID uint64, failedUids *string, now uint64) error
	Fail(ctx context.Context, batchID uint64, now uint64) error
	List(ctx context.Context, convID uint64, taskID uint64, operator uint64) ([]*po.GroupMemberBatch, error)
}
type groupMemberBatchRepository struct{ db *gorm.DB }

func NewGroupMemberBatchRepository(db *gorm.DB) GroupMemberBatchRepository {
	return &groupMemberBatchRepository{db: db}
}
func (r *groupMemberBatchRepository) CreateManyTx(ctx context.Context, tx *gorm.DB, rows []*po.GroupMemberBatch) error {
	if tx == nil {
		return fmt.Errorf("create group batches: %w", xmysql.ErrNoTransaction)
	}
	if len(rows) == 0 {
		return nil
	}
	if err := tx.WithContext(ctx).CreateInBatches(rows, groupMemberBatchWriteSize).Error; err != nil {
		return fmt.Errorf("create group batches: %w", err)
	}
	return nil
}
func (r *groupMemberBatchRepository) ClaimTx(ctx context.Context, tx *gorm.DB, now uint64) ([]*po.GroupMemberBatch, error) {
	if tx == nil {
		return nil, fmt.Errorf("claim group batches: %w", xmysql.ErrNoTransaction)
	}
	var rows []*po.GroupMemberBatch
	if err := tx.WithContext(ctx).Select("batch_id,conv_id").Where("status=? AND published_ts=0 AND available_ts<=?", po.GroupMemberBatchPending, now).Order("batch_id").Limit(groupMemberBatchClaimLimit).Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("claim group batches: %w", err)
	}
	leaseUntil := now + uint64(groupMemberBatchLeaseDuration.Milliseconds())
	for _, row := range rows {
		if err := tx.WithContext(ctx).Model(&po.GroupMemberBatch{}).Where("batch_id=?", row.BatchId).Update("available_ts", leaseUntil).Error; err != nil {
			return nil, fmt.Errorf("lease group batch: %w", err)
		}
	}
	return rows, nil
}
func (r *groupMemberBatchRepository) MarkPublished(ctx context.Context, batchID uint64, now uint64) error {
	if err := r.db.WithContext(ctx).Model(&po.GroupMemberBatch{}).Where("batch_id=?", batchID).Update("published_ts", now).Error; err != nil {
		return fmt.Errorf("mark group batch published: %w", err)
	}
	return nil
}
func (r *groupMemberBatchRepository) LockTx(ctx context.Context, tx *gorm.DB, batchID uint64) (*po.GroupMemberBatch, error) {
	if tx == nil {
		return nil, fmt.Errorf("lock group batch: %w", xmysql.ErrNoTransaction)
	}
	var row po.GroupMemberBatch
	if err := tx.WithContext(ctx).Select("batch_id,conv_id,operator_uid,operation,base_member_ver,member_uids,member_count,status").Where("batch_id=?", batchID).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("lock group batch: %w", err)
	}
	return &row, nil
}
func (r *groupMemberBatchRepository) CompleteTx(ctx context.Context, tx *gorm.DB, batchID uint64, failedUids *string, now uint64) error {
	if tx == nil {
		return fmt.Errorf("finish group batch: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Model(&po.GroupMemberBatch{}).Where("batch_id=? AND status=?", batchID, po.GroupMemberBatchPending).Updates(map[string]any{"status": po.GroupMemberBatchCompleted, "failed_member_uids": failedUids, "completed_ts": now}).Error; err != nil {
		return fmt.Errorf("finish group batch: %w", err)
	}
	return nil
}
func (r *groupMemberBatchRepository) Fail(ctx context.Context, batchID uint64, now uint64) error {
	if err := r.db.WithContext(ctx).Model(&po.GroupMemberBatch{}).Where("batch_id=? AND status=?", batchID, po.GroupMemberBatchPending).Updates(map[string]any{"status": po.GroupMemberBatchFailed, "completed_ts": now}).Error; err != nil {
		return fmt.Errorf("fail group batch: %w", err)
	}
	return nil
}
func (r *groupMemberBatchRepository) List(ctx context.Context, convID uint64, taskID uint64, operator uint64) ([]*po.GroupMemberBatch, error) {
	var rows []*po.GroupMemberBatch
	query := r.db.WithContext(ctx).Select("batch_id,member_uids,member_count,status,failed_member_uids").Where("conv_id=?", convID)
	if operator != 0 {
		query = query.Where("operator_uid=?", operator)
	}
	if taskID != 0 {
		query = query.Where("task_id=?", taskID)
	}
	if err := query.Order("batch_id").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query group creation progress: %w", err)
	}
	return rows, nil
}
