package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"lark/domain/po"
	"lark/domain/repo"
)

const (
	recordTimeout       = 5 * time.Second
	maxResultCharacters = 512
)

// Job 仅定义任务行为；调度、运行状态和持久化由执行器管理。
type Job interface {
	Name() string
	Spec() string
	Run(ctx context.Context, args []string) error
}

type Runner struct {
	records repo.JobRecordRepository
	now     func() time.Time
}

func NewRunner(records repo.JobRecordRepository, now func() time.Time) *Runner {
	return &Runner{records: records, now: now}
}

func (r *Runner) Run(ctx context.Context, job Job, args []string) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	start := r.now()
	record := &po.JobRecord{
		JobName: job.Name(), CronExpr: job.Spec(),
		Args: strings.Join(args, ","), StartedAt: &start, ExecStatus: po.JobRunRunning,
		CreatedTs: start.UnixMilli(), UpdatedTs: start.UnixMilli(),
	}
	if err := r.records.Create(ctx, record); err != nil {
		return fmt.Errorf("record job %s: %w", job.Name(), err)
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("job %s panicked: %v", job.Name(), recovered)
		}
		status, message := po.JobRunSuccess, "Success"
		if err != nil {
			status, message = po.JobRunFailed, err.Error()
		}
		if ctx.Err() != nil {
			status, message = po.JobRunKilled, ctx.Err().Error()
			err = errors.Join(err, ctx.Err())
		}
		// 取消执行后仍需用独立、有界的上下文写入终态。
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
		defer cancel()
		if utf8.RuneCountInString(message) > maxResultCharacters {
			message = string([]rune(message)[:maxResultCharacters])
		}
		err = errors.Join(err, r.records.Finish(finishCtx, record.ID, status, message, r.now()))
	}()
	return job.Run(ctx, args)
}
