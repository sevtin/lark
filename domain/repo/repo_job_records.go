package repo

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"lark/domain/po"
)

type JobRecordRepository interface {
	Create(ctx context.Context, record *po.JobRecord) error
	Finish(ctx context.Context, id int64, execStatus po.JobRunStatus, resultMsg string, finishedAt time.Time) error
}

type jobRecordRepository struct{ db *gorm.DB }

func NewJobRecordRepository(db *gorm.DB) JobRecordRepository {
	return &jobRecordRepository{db: db}
}

func (r *jobRecordRepository) Create(ctx context.Context, record *po.JobRecord) error {
	if err := r.db.WithContext(ctx).Create(record).Error; err != nil {
		return fmt.Errorf("create job record: %w", err)
	}
	return nil
}

func (r *jobRecordRepository) Finish(ctx context.Context, id int64, execStatus po.JobRunStatus, resultMsg string, finishedAt time.Time) error {
	result := r.db.WithContext(ctx).Model(&po.JobRecord{}).
		Where("id = ? AND exec_status = ? AND deleted_ts = 0", id, po.JobRunRunning).
		Updates(map[string]any{
			"exec_status": execStatus,
			"result_msg":  resultMsg,
			"finished_at": finishedAt,
			"updated_ts":  finishedAt.UnixMilli(),
		})
	if result.Error != nil {
		return fmt.Errorf("finish job record %d: %w", id, result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("finish running job record %d: %w", id, ErrNotFound)
	}
	return nil
}
