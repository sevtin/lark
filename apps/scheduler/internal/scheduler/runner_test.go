package scheduler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"lark/domain/po"
)

type stubJob struct {
	name string
	spec string
	run  func(context.Context, []string) error
}

func (j stubJob) Name() string                                 { return j.name }
func (j stubJob) Spec() string                                 { return j.spec }
func (j stubJob) Run(ctx context.Context, args []string) error { return j.run(ctx, args) }

type memoryRecords struct {
	created   *po.JobRecord
	status    po.JobRunStatus
	message   string
	end       time.Time
	createErr error
	finishErr error
	finished  bool
}

func (r *memoryRecords) Create(ctx context.Context, record *po.JobRecord) error {
	if r.createErr != nil {
		return r.createErr
	}
	record.ID = 1
	r.created = record
	return nil
}

func (r *memoryRecords) Finish(ctx context.Context, id int64, status po.JobRunStatus, message string, end time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.finished, r.status, r.message, r.end = true, status, message, end
	return r.finishErr
}

func TestRunnerTerminalStatus(t *testing.T) {
	failure := errors.New("job failed")
	for _, tc := range []struct {
		name   string
		run    func(context.CancelFunc) error
		status po.JobRunStatus
		want   error
	}{
		{name: "success", run: func(context.CancelFunc) error { return nil }, status: po.JobRunSuccess},
		{name: "failure", run: func(context.CancelFunc) error { return failure }, status: po.JobRunFailed, want: failure},
		{name: "panic", run: func(context.CancelFunc) error { panic("boom") }, status: po.JobRunFailed},
		{name: "canceled", run: func(cancel context.CancelFunc) error { cancel(); return nil }, status: po.JobRunKilled, want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			records := &memoryRecords{}
			now := time.Unix(100, 0)
			runner := NewRunner(records, func() time.Time { return now })
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			job := stubJob{name: "test", run: func(context.Context, []string) error { return tc.run(cancel) }}
			err := runner.Run(ctx, job, []string{"a", "b"})
			if tc.name == "panic" {
				if err == nil || !strings.Contains(err.Error(), "boom") {
					t.Fatalf("panic error: %v", err)
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if !records.finished || records.status != tc.status || records.end != now {
				t.Fatalf("unexpected terminal record: %+v", records)
			}
			if records.created.CreatedTs != now.UnixMilli() || records.created.ExecStatus != po.JobRunRunning {
				t.Fatalf("unexpected initial record: %+v", records.created)
			}
		})
	}
}

func TestRunnerRecordFailures(t *testing.T) {
	failure := errors.New("database unavailable")
	t.Run("create prevents execution", func(t *testing.T) {
		records := &memoryRecords{createErr: failure}
		runner := NewRunner(records, time.Now)
		job := stubJob{name: "test", run: func(context.Context, []string) error { t.Fatal("job ran without record"); return nil }}
		if err := runner.Run(t.Context(), job, nil); !errors.Is(err, failure) {
			t.Fatal(err)
		}
		if records.finished {
			t.Fatal("finished record after failed create")
		}
	})
	t.Run("finish error preserved", func(t *testing.T) {
		records := &memoryRecords{finishErr: failure}
		runner := NewRunner(records, time.Now)
		job := stubJob{name: "test", run: func(context.Context, []string) error { return errors.New(strings.Repeat("错", maxResultCharacters+1)) }}
		if err := runner.Run(t.Context(), job, nil); !errors.Is(err, failure) {
			t.Fatal(err)
		}
		if len([]rune(records.message)) != maxResultCharacters {
			t.Fatal("result not truncated by characters")
		}
	})
}
