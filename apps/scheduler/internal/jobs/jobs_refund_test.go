package jobs

import (
	"context"
	"errors"
	"golang.org/x/sync/semaphore"
	dto "lark/pkg/proto/dto_wallet"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type refundReader struct {
	read func(bool, uint64, uint64, uint64, int) ([]*dto.ReturnCandidate, error)
}

func (r refundReader) Candidates(_ context.Context, retry bool, h, a, id uint64, limit int) ([]*dto.ReturnCandidate, error) {
	return r.read(retry, h, a, id, limit)
}
func TestRefundJobsShareConcurrencyAndIsolateFailures(t *testing.T) {
	quota := semaphore.NewWeighted(refundRPCConcurrency)
	var active, maximum atomic.Int64
	process := func(ctx context.Context, id uint64) (uint32, error) {
		n := active.Add(1)
		defer active.Add(-1)
		for {
			old := maximum.Load()
			if n <= old || maximum.CompareAndSwap(old, n) {
				break
			}
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(time.Millisecond):
		}
		if id%2 == 0 {
			return 0, errors.New("one RPC failed")
		}
		return 1, nil
	}
	rows := make([]*dto.ReturnCandidate, 30)
	for i := range rows {
		rows[i] = &dto.ReturnCandidate{BizId: uint64(i + 1), DueTs: uint64(i + 10)}
	}
	var workers sync.WaitGroup
	for range 2 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			j := refundJob{quota: quota, process: process, rpcTimeout: time.Second}
			attempted, failures := j.processBatch(t.Context(), rows)
			if failures != 15 {
				t.Errorf("failure isolation: %d", failures)
			}
			for _, v := range attempted {
				if !v {
					t.Error("failure cancelled sibling")
				}
			}
		}()
	}
	workers.Wait()
	if maximum.Load() > refundRPCConcurrency || maximum.Load() < 2 {
		t.Fatalf("actual concurrency=%d", maximum.Load())
	}
}
func TestRefundCursorUsesOriginalOrderAndPreservesUnattemptedSuffix(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	j := &refundJob{name: "test", quota: semaphore.NewWeighted(1), rpcTimeout: time.Second, batchSize: 3, now: func(context.Context) (uint64, error) { return 100, nil }}
	j.reader = refundReader{read: func(_ bool, h, a, id uint64, _ int) ([]*dto.ReturnCandidate, error) {
		if h != 100 || a != 0 || id != 0 {
			t.Errorf("unexpected scan boundary %d/%d/%d", h, a, id)
		}
		return []*dto.ReturnCandidate{{BizId: 10, DueTs: 7}, {BizId: 20, DueTs: 8}, {BizId: 30, DueTs: 9}}, nil
	}}
	j.process = func(_ context.Context, id uint64) (uint32, error) { cancel(); return 0, errors.New("result unknown") }
	if err := j.scanQueue(ctx, 0); err == nil {
		t.Fatal("cancelled scan accepted")
	}
	// Worker scheduling can choose any waiting index first; only an attempted contiguous prefix can advance.
	if j.cursors[0].afterID != 0 && j.cursors[0].afterID != 10 {
		t.Fatalf("cursor skipped unattempted items: %+v", j.cursors[0])
	}
	if j.cursors[0].through != 100 {
		t.Fatal("fixed upper bound was lost")
	}
}
func TestRefundScanFailureRetainsCursorAndNormalSkipsAreNotErrors(t *testing.T) {
	j := &refundJob{name: "test", quota: semaphore.NewWeighted(1), rpcTimeout: time.Second, batchSize: 2, cursors: [2]scanCursor{{through: 100, afterTime: 10, afterID: 9}}}
	j.reader = refundReader{read: func(bool, uint64, uint64, uint64, int) ([]*dto.ReturnCandidate, error) {
		return nil, errors.New("database failed")
	}}
	if err := j.scanQueue(t.Context(), 0); err == nil || j.cursors[0].afterID != 9 {
		t.Fatal("query failure advanced cursor")
	}
	j.reader = refundReader{read: func(bool, uint64, uint64, uint64, int) ([]*dto.ReturnCandidate, error) {
		return []*dto.ReturnCandidate{{BizId: 20, DueTs: 11}}, nil
	}}
	j.process = func(context.Context, uint64) (uint32, error) { return 4, nil }
	if err := j.scanQueue(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if j.cursors[0] != (scanCursor{}) {
		t.Fatal("completed traversal did not wrap")
	}
	if j.Spec() != "0 */5 * * * *" {
		t.Fatal("not every five minutes")
	}
}
