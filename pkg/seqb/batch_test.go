package seqb

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestBatchKeysValidateAndSortNumerically(t *testing.T) {
	ids, failures, err := batchKeys(map[string]int64{"10": 5, "2": 0, "18446744073709551615": 7})
	if err != nil || len(failures) != 0 || fmt.Sprint(ids) != "[2 10 18446744073709551615]" {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
	for _, floors := range []map[string]int64{{"01": 0}, {"1": -1}, {"1": MaxSeq}, {"18446744073709551616": 0}} {
		if ids, failures, err := batchKeys(floors); err != nil || len(ids) != 0 || len(failures) != len(floors) {
			t.Fatalf("invalid floors accepted: %v", floors)
		}
	}
	oversized := make(map[string]int64)
	for i := 0; i <= MaxBatchKeys; i++ {
		oversized[fmt.Sprint(i)] = 0
	}
	if _, _, err := batchKeys(oversized); err == nil {
		t.Fatal("unbounded sequence transaction")
	}
}
func TestBatchNextAfterStrictFloorAndSingleAllocatorInterop(t *testing.T) {
	cfg := testConfig(t, ModeStrict)
	a, b := testAllocator(t, cfg), testAllocator(t, cfg)
	floors := make(map[string]int64, MaxBatchKeys)
	for i := 1; i <= MaxBatchKeys; i++ {
		floors[fmt.Sprint(i)] = int64(i * 10)
	}
	values, err := a.NextBatchAfter(t.Context(), floors)
	if err != nil {
		t.Fatal(err)
	}
	for id, floor := range floors {
		if values.Values[id] != floor+1 {
			t.Fatalf("%s=%d", id, values.Values[id])
		}
	}
	single, err := b.NextAfter(t.Context(), "2", 0)
	if err != nil || single != 22 {
		t.Fatalf("single=%d err=%v", single, err)
	}
	next, err := a.NextBatchAfter(t.Context(), map[string]int64{"2": 0, "10": 1000})
	if err != nil || next.Values["2"] != 23 || next.Values["10"] != 1001 {
		t.Fatalf("next=%v err=%v", next, err)
	}
}
func TestBatchNextAfterConcurrentAndPartialExhaustion(t *testing.T) {
	cfg := testConfig(t, ModeStrict)
	a, b := testAllocator(t, cfg), testAllocator(t, cfg)
	var lock sync.Mutex
	seen := map[int64]bool{}
	var wg sync.WaitGroup
	for _, allocator := range []*Allocator{a, b} {
		wg.Go(func() {
			for range 10 {
				values, err := allocator.NextBatchAfter(t.Context(), map[string]int64{"2": 0, "10": 0})
				if err != nil {
					t.Error(err)
					return
				}
				lock.Lock()
				if seen[values.Values["2"]] {
					t.Error("duplicate sequence")
				}
				seen[values.Values["2"]] = true
				lock.Unlock()
			}
		})
	}
	wg.Wait()
	if len(seen) != 20 {
		t.Fatalf("unique=%d", len(seen))
	}
	if _, err := a.NextBatchAfter(t.Context(), map[string]int64{"30": MaxSeq - 1}); err != nil {
		t.Fatal(err)
	}
	partial, err := b.NextBatchAfter(t.Context(), map[string]int64{"20": 0, "30": 0})
	if err != nil || partial.Values["20"] != 1 || !errors.Is(partial.Failures["30"], ErrExhausted) {
		t.Fatalf("partial=%v err=%v", partial, err)
	}
	value, err := a.NextAfter(t.Context(), "20", 0)
	if err != nil || value != 2 {
		t.Fatalf("partial batch did not advance the successful counter: %d %v", value, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.NextBatchAfter(ctx, map[string]int64{"20": 0}); err == nil {
		t.Fatal("cancelled batch succeeded")
	}
}
