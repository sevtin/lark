package seqb

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestNextAfterSkipsCachedSegmentsAndReservesAboveFloor(t *testing.T) {
	for _, mode := range []string{ModeFast, ModeStrict} {
		t.Run(mode, func(t *testing.T) {
			cfg := testConfig(t, mode)
			a := testAllocator(t, cfg)
			b := testAllocator(t, cfg)
			for _, floor := range []int64{10, 70, 1000000000, 5} {
				id := fmt.Sprint(floor)
				if mode == ModeFast {
					if err := a.Warm(t.Context(), testID(id)); err != nil {
						t.Fatal(err)
					}
				}
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				got, err := a.NextAfter(ctx, testID(id), floor)
				cancel()
				if err != nil || got != floor+1 {
					t.Fatalf("floor=%d got=%d: %v", floor, got, err)
				}
				next, err := b.Next(t.Context(), testID(id))
				if err != nil || next != got+1 {
					t.Fatalf("peer continued at %d after %d: %v", next, got, err)
				}
				// Supplying an older floor must never lower the shared cursor.
				last, err := a.NextAfter(t.Context(), testID(id), 0)
				if err != nil || last != next+1 {
					t.Fatalf("cursor regressed: %d %v", last, err)
				}
			}
		})
	}
}

func TestNextAfterConcurrentAllocatorsAndCacheLoss(t *testing.T) {
	cfg := testConfig(t, ModeFast)
	a, b := testAllocator(t, cfg), testAllocator(t, cfg)
	const id = "shared-floor"
	if err := a.Warm(t.Context(), testID(id)); err != nil {
		t.Fatal(err)
	}
	const floor int64 = 1000000000
	var group sync.WaitGroup
	values := make(chan int64, 64)
	for n := 0; n < 64; n++ {
		allocator := a
		if n%2 == 1 {
			allocator = b
		}
		group.Go(func() {
			value, err := allocator.NextAfter(t.Context(), testID(id), floor)
			if err != nil {
				t.Error(err)
				return
			}
			values <- value
		})
	}
	group.Wait()
	close(values)
	seen := map[int64]bool{}
	high := floor
	for value := range values {
		if value <= floor || seen[value] {
			t.Fatalf("duplicate or below floor: %d", value)
		}
		seen[value] = true
		high = max(high, value)
	}
	key, _ := a.keys(testID(id))
	if err := a.rdb.Del(t.Context(), key).Err(); err != nil {
		t.Fatal(err)
	}
	got, err := b.NextAfter(t.Context(), testID(id), floor)
	if err != nil || got <= high {
		t.Fatalf("cache loss reused numbers: %d <= %d: %v", got, high, err)
	}
}

func TestNextAfterValidatesFloorAndSupportsLastSequence(t *testing.T) {
	for _, mode := range []string{ModeFast, ModeStrict} {
		t.Run(mode, func(t *testing.T) {
			a := testAllocator(t, testConfig(t, mode))
			if _, err := a.NextAfter(t.Context(), testID("invalid"), -1); err == nil {
				t.Fatal("negative floor accepted")
			}
			if _, err := a.NextAfter(t.Context(), testID("exhausted"), MaxSeq); !errors.Is(err, ErrExhausted) {
				t.Fatalf("exhaustion: %v", err)
			}
			got, err := a.NextAfter(t.Context(), testID("last"), MaxSeq-1)
			if err != nil || got != MaxSeq {
				t.Fatalf("last number: %d %v", got, err)
			}
		})
	}
}

func TestNumericConversationIDsRemainDistinct(t *testing.T) {
	a := testAllocator(t, testConfig(t, ModeStrict))
	for _, id := range []string{"0", "1", "9007199254740992", "9007199254740993", "18446744073709551615"} {
		for want := int64(1); want <= 2; want++ {
			got, err := a.Next(t.Context(), id)
			if err != nil || got != want {
				t.Fatalf("id=%s seq=%d want=%d err=%v", id, got, want, err)
			}
		}
	}
	for _, id := range []string{"-1", "+1", "01", "message:1", "18446744073709551616"} {
		if _, err := a.Next(t.Context(), id); err == nil {
			t.Fatalf("invalid id accepted: %q", id)
		}
	}
}

func TestFastNextAfterConsumesFinalPartialSegment(t *testing.T) {
	cfg := testConfig(t, ModeFast)
	a := testAllocator(t, cfg)
	const id = "4321"
	if err := a.store.db.Exec("INSERT INTO seq_counters(namespace,conv_id,high_watermark) VALUES(?,?,?)", cfg.Namespace, id, MaxSeq-8).Error; err != nil {
		t.Fatal(err)
	}
	for want := MaxSeq - 7; want <= MaxSeq; want++ {
		got, err := a.NextAfter(t.Context(), id, MaxSeq-20)
		if err != nil || got != want {
			t.Fatalf("tail got=%d want=%d: %v", got, want, err)
		}
	}
	if _, err := a.Next(t.Context(), id); !errors.Is(err, ErrExhausted) {
		t.Fatalf("exhaustion: %v", err)
	}
}

func TestFastBatchCanCrossIntoFinalPartialSegment(t *testing.T) {
	cfg := testConfig(t, ModeFast)
	a := testAllocator(t, cfg)
	const id = "4322"
	if err := a.store.db.Exec("INSERT INTO seq_counters(namespace,conv_id,high_watermark) VALUES(?,?,?)", cfg.Namespace, id, MaxSeq-80).Error; err != nil {
		t.Fatal(err)
	}
	first, err := a.Next(t.Context(), id)
	if err != nil || first != MaxSeq-79 {
		t.Fatalf("first: %d %v", first, err)
	}
	batch, err := a.Allocate(t.Context(), id, 64)
	if err != nil || batch.Start != first+1 || batch.End != MaxSeq-15 {
		t.Fatalf("crossing batch: %+v %v", batch, err)
	}
	// A too-large request must fail promptly without consuming the remaining tail.
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := a.Allocate(ctx, id, 16); !errors.Is(err, ErrExhausted) {
		t.Fatalf("oversized tail: %v", err)
	}
	tail, err := a.Allocate(t.Context(), id, 15)
	if err != nil || tail.End != MaxSeq {
		t.Fatalf("tail after oversized request: %+v %v", tail, err)
	}
}
