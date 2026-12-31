package scheduler

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/robfig/cron/v3"
)

var ErrAlreadyRunning = errors.New("job is already running")

type JobRunner interface {
	Run(ctx context.Context, job Job, args []string) error
}

type task struct {
	job      Job
	schedule cron.Schedule
	running  atomic.Bool
}

// Scheduler 构造后任务集合不变；每个实例仅启动一次。
type Scheduler struct {
	cron    *cron.Cron
	tasks   map[string]*task
	runner  JobRunner
	report  func(error)
	started atomic.Bool
	cancel  context.CancelFunc
}

func New(jobs []Job, runner JobRunner, report func(error)) (*Scheduler, error) {
	if runner == nil || report == nil {
		return nil, errors.New("scheduler requires runner and error reporter")
	}
	s := &Scheduler{
		cron:   cron.New(),
		tasks:  make(map[string]*task),
		runner: runner,
		report: report,
	}
	parser := cron.NewParser(cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
	for _, job := range jobs {
		if job == nil || job.Name() == "" {
			return nil, errors.New("job name is required")
		}
		if _, exists := s.tasks[job.Name()]; exists {
			return nil, fmt.Errorf("duplicate job %q", job.Name())
		}
		schedule, err := parser.Parse(job.Spec())
		if err != nil {
			return nil, fmt.Errorf("parse schedule for %s: %w", job.Name(), err)
		}
		task := &task{job: job, schedule: schedule}
		s.tasks[job.Name()] = task
	}
	return s, nil
}

// Start 启动定时调度；任务共用可取消上下文，启动和停止由生命周期顺序调用。
func (s *Scheduler) Start(parent context.Context) error {
	if !s.started.CompareAndSwap(false, true) {
		return errors.New("scheduler has already started")
	}
	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel
	for _, task := range s.tasks {
		s.cron.Schedule(task.schedule, cron.FuncJob(func() {
			err := s.execute(ctx, task, nil)
			if err != nil && !errors.Is(err, ErrAlreadyRunning) {
				s.report(fmt.Errorf("scheduled job %s: %w", task.job.Name(), err))
			}
		}))
	}
	s.cron.Start()
	return nil
}

// Stop 取消任务并等待当前执行退出，超时由调用方的停机上下文控制。
func (s *Scheduler) Stop(ctx context.Context) error {
	if s.cancel != nil {
		s.cancel()
	}
	select {
	case <-s.cron.Stop().Done():
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Scheduler) execute(ctx context.Context, task *task, args []string) error {
	if !task.running.CompareAndSwap(false, true) {
		return ErrAlreadyRunning
	}
	defer task.running.Store(false)
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.runner.Run(ctx, task.job, args)
}
