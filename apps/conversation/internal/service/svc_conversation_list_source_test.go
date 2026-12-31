package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestListReadRetryAllowsCommitBurstToSettle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var committed atomic.Bool
		go func() {
			time.Sleep(15 * time.Millisecond)
			committed.Store(true)
		}()
		started := time.Now()
		if err := waitListReadRetry(t.Context(), 0); err != nil {
			t.Fatal(err)
		}
		if time.Now() != started {
			t.Fatal("initial read was delayed")
		}
		if err := waitListReadRetry(t.Context(), 1); err != nil {
			t.Fatal(err)
		}
		if !committed.Load() {
			t.Fatal("retry did not allow the concurrent commit to settle")
		}
	})
}

func TestListReadRetryStopsWhenRequestIsCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() { time.Sleep(time.Millisecond); cancel() }()
		if err := waitListReadRetry(ctx, 1); !errors.Is(err, context.Canceled) {
			t.Fatalf("retry cancellation: %v", err)
		}
		canceled := time.Now()
		if err := waitListReadRetry(ctx, 2); !errors.Is(err, context.Canceled) {
			t.Fatalf("already canceled retry: %v", err)
		}
		if time.Now() != canceled {
			t.Fatal("canceled request waited before returning")
		}
	})
}
