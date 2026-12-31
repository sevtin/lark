package scheduler

import (
	"context"
	"errors"
	"testing"
	"time"
)

type runnerFunc func(context.Context, Job, []string) error

func (f runnerFunc) Run(ctx context.Context, job Job, args []string) error { return f(ctx, job, args) }

func TestSchedulerValidation(t *testing.T) {
	runner := runnerFunc(func(context.Context, Job, []string) error { return nil })
	job := stubJob{name: "test", spec: "@every 1s"}
	for _, jobs := range [][]Job{
		{nil}, {stubJob{}}, {job, job}, {stubJob{name: "empty spec"}}, {stubJob{name: "invalid spec", spec: "wrong"}},
	} {
		if _, err := New(jobs, runner, func(error) {}); err == nil {
			t.Fatalf("accepted invalid jobs: %+v", jobs)
		}
	}
}

func TestSchedulerOverlapAndCancellation(t *testing.T) {
	started := make(chan struct{})
	runner := runnerFunc(func(ctx context.Context, _ Job, _ []string) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	job := stubJob{name: "test", spec: "@every 1s"}
	s, err := New([]Job{job}, runner, func(error) {})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.execute(ctx, s.tasks[job.Name()], nil) }()
	<-started
	if err := s.execute(ctx, s.tasks[job.Name()], nil); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if s.tasks[job.Name()].running.Load() {
		t.Fatal("running flag retained after cancellation")
	}
}

func TestSchedulerStopWaitsForExecution(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	runner := runnerFunc(func(ctx context.Context, _ Job, _ []string) error {
		close(started)
		<-ctx.Done()
		close(canceled)
		<-release
		return ctx.Err()
	})
	s, err := New([]Job{stubJob{name: "test", spec: "@every 1s"}}, runner, func(error) {})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		close(release)
		if err := s.Stop(ctx); err != nil {
			t.Error(err)
		}
	}()
	if err := s.Start(ctx); err == nil {
		t.Fatal("scheduler started twice")
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("scheduled job did not start")
	}
	stopCtx, stopCancel := context.WithCancel(ctx)
	stopCancel()
	if err := s.Stop(stopCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("stop did not respect deadline: %v", err)
	}
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("job was not canceled")
	}
}
