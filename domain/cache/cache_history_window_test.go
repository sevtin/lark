package cache

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lark/domain/query"
	"lark/domain/repo"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_msg"
)

type windowMessages struct {
	repo.MessageRepository
	metadata func(context.Context, uint64, uint64, bool, int) ([]*dto.ListMessage, error)
	bodies   func(context.Context, []uint64) ([]*pb.Message, error)
}

func (r windowMessages) HistoryMetadata(ctx context.Context, _ uint64, cursor uint64, lower uint64, forward bool, limit int) ([]*dto.ListMessage, error) {
	return r.metadata(ctx, cursor, lower, forward, limit)
}
func (r windowMessages) HistoryMessages(ctx context.Context, _ uint64, seqs []uint64) ([]*pb.Message, error) {
	return r.bodies(ctx, seqs)
}

type windowSource struct {
	query.HistoryPositionQuery
	mu    sync.Mutex
	epoch string
	event uint64
	err   error
}

func (s *windowSource) Current(context.Context, uint64) (query.HistoryPosition, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return query.HistoryPosition{ConvID: 2, Epoch: s.epoch, MsgSeq: 500, EventSeq: s.event}, s.err
}
func (s *windowSource) position() query.HistoryPosition {
	p, _ := s.Current(context.Background(), 2)
	return p
}

func TestHistoryWindowVersionsCoverageAndIsolation(t *testing.T) {
	base, ctx := testSocialCache(t)
	source := &windowSource{epoch: "epoch-a", event: 1}
	var reads atomic.Int32
	messages := windowMessages{metadata: func(_ context.Context, cursor uint64, lower uint64, forward bool, limit int) ([]*dto.ListMessage, error) {
		reads.Add(1)
		rows := []*dto.ListMessage{}
		if forward {
			for seq := max(cursor, lower) + 1; seq <= 500 && len(rows) < limit; seq++ {
				rows = append(rows, &dto.ListMessage{ConvId: 2, MsgSeq: seq})
			}
		} else {
			upper := uint64(500)
			if cursor > 0 {
				upper = cursor - 1
			}
			for seq := upper; seq > lower && len(rows) < limit; seq-- {
				rows = append(rows, &dto.ListMessage{ConvId: 2, MsgSeq: seq})
			}
		}
		return rows, nil
	}}
	c, err := NewHistoryWindowCache(base.client, messages, source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	first, err := c.Page(ctx, source.position(), 0, 0, false, 200)
	if err != nil || len(first.Items) != 200 {
		t.Fatalf("first: %+v %v", first, err)
	}
	first.Items[0].MsgSeq = 1
	cached, err := c.Page(ctx, source.position(), 0, 0, false, 200)
	if err != nil || len(cached.Items) != 200 || cached.Items[0].MsgSeq != 500 || !cached.More || reads.Load() != 1 {
		t.Fatalf("cache did not isolate/refill: %+v %v reads=%d", cached, err, reads.Load())
	}
	next, err := c.Page(ctx, source.position(), 480, 0, false, 200)
	if err != nil || next.Items[0].MsgSeq != 479 || !next.More || reads.Load() != 1 {
		t.Fatalf("recent pagination: %+v %v", next, err)
	}
	deep, err := c.Page(ctx, source.position(), 200, 0, false, 200)
	if err != nil || deep.Items[0].MsgSeq != 199 || reads.Load() != 2 {
		t.Fatalf("deep fallback: %+v %v", deep, err)
	}
	forward, err := c.Page(ctx, source.position(), 499, 0, true, 200)
	if err != nil || len(forward.Items) != 1 || forward.Items[0].MsgSeq != 500 || forward.More || reads.Load() != 2 {
		t.Fatalf("forward: %+v %v", forward, err)
	}
	bounded, err := c.Page(ctx, source.position(), 0, 498, false, 200)
	if err != nil || len(bounded.Items) != 2 || bounded.Items[1].MsgSeq != 499 || bounded.More {
		t.Fatalf("cached history ended at lower bound: %v %v", bounded, err)
	}
	bounded, err = c.Page(ctx, source.position(), 200, 198, false, 200)
	if err != nil || len(bounded.Items) != 1 || bounded.Items[0].MsgSeq != 199 || bounded.More {
		t.Fatalf("database history ended at lower bound: %v %v", bounded, err)
	}

	source.mu.Lock()
	source.event = 2
	source.mu.Unlock()

	if _, err = c.Page(ctx, source.position(), 0, 0, false, 200); err != nil || reads.Load() != 4 {
		t.Fatalf("event invalidation: %v", err)
	}
	source.mu.Lock()
	source.epoch = "epoch-b"
	source.mu.Unlock()
	if _, err = c.Page(ctx, source.position(), 0, 0, false, 200); err != nil || reads.Load() != 5 {
		t.Fatalf("epoch invalidation: %v", err)
	}
	source.mu.Lock()
	source.event++
	source.err = errors.New("source unavailable")
	source.mu.Unlock()
	if _, err = c.Page(ctx, source.position(), 0, 0, false, 200); err == nil {
		t.Fatal("cache concealed SQL source failure")
	}
}

func TestHistoryWindowChangedDuringFillIsNotPublished(t *testing.T) {
	base, ctx := testSocialCache(t)
	source := &windowSource{epoch: "test", event: 1}
	var reads atomic.Int32
	messages := windowMessages{metadata: func(_ context.Context, cursor uint64, _ uint64, forward bool, _ int) ([]*dto.ListMessage, error) {
		if forward || cursor != 501 {
			return nil, errors.New("window not bounded by initial head")
		}
		reads.Add(1)
		source.mu.Lock()
		source.event++
		source.mu.Unlock()
		return []*dto.ListMessage{{ConvId: 2, MsgSeq: 500}}, nil
	}}
	c, err := NewHistoryWindowCache(base.client, messages, source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	for range 2 {
		if _, err := c.Page(ctx, source.position(), 0, 0, false, 200); err != nil {
			t.Fatal(err)
		}
	}
	if reads.Load() != 2 {
		t.Fatal("published unstable window")
	}
	keys, err := base.client.Raw().Keys(ctx, base.client.RealKey("history:window:*")).Result()
	if err != nil || len(keys) != 0 {
		t.Fatalf("unstable window persisted: %v %v", keys, err)
	}
}

func TestHistoryBodiesBatchVersionAndEpoch(t *testing.T) {
	base, ctx := testSocialCache(t)
	var reads atomic.Int32
	version := uint64(1)
	messages := windowMessages{bodies: func(_ context.Context, seqs []uint64) ([]*pb.Message, error) {
		reads.Add(1)
		rows := []*pb.Message{}
		for _, seq := range seqs {
			rows = append(rows, &pb.Message{ConvId: 2, MsgSeq: seq, ChangeSeq: version, Body: []byte("current")})
		}
		return rows, nil
	}}
	c, err := NewMessageCache(base.client, messages)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	metadata := []*dto.ListMessage{{ConvId: 2, MsgSeq: 9, ChangeSeq: 1}, {ConvId: 2, MsgSeq: 8, ChangeSeq: 1}}
	first, err := c.GetBatch(ctx, "epoch-a", 2, metadata)
	if err != nil || len(first) != 2 || reads.Load() != 1 {
		t.Fatalf("batch read: %+v %v", first, err)
	}
	first[9].Body = []byte("mutated")
	cached, err := c.GetBatch(ctx, "epoch-a", 2, metadata)
	if err != nil || string(cached[9].Body) != "current" || reads.Load() != 1 {
		t.Fatalf("cache isolation: %+v %v", cached, err)
	}
	version = 2
	metadata[0].ChangeSeq = 2
	metadata[1].ChangeSeq = 2
	if _, err = c.GetBatch(ctx, "epoch-a", 2, metadata); err != nil || reads.Load() != 2 {
		t.Fatalf("version invalidation: %v", err)
	}
	if _, err = c.GetBatch(ctx, "epoch-b", 2, metadata); err != nil || reads.Load() != 3 {
		t.Fatalf("epoch invalidation: %v", err)
	}
	// A body changed after the metadata snapshot must never satisfy the old fingerprint.
	metadata[0].ChangeSeq = 3
	rows, err := c.GetBatch(ctx, "epoch-b", 2, metadata[:1])
	if err != nil || len(rows) != 0 {
		t.Fatalf("mismatched version exposed: %+v %v", rows, err)
	}
}

func TestHistoryWindowSliceProof(t *testing.T) {
	window := historyWindow{Complete: false}
	for seq := uint64(201); seq > 0; seq-- {
		window.Items = append(window.Items, &dto.ListMessage{ConvId: 2, MsgSeq: seq})
	}
	p, ok := window.page("e", 3, 0, false, 200)
	if !ok || len(p.Items) != 1 || p.Items[0].MsgSeq != 2 || !p.More {
		t.Fatalf("lost continuation proof: %+v %t", p, ok)
	}
	if _, ok = window.page("e", 2, 0, false, 200); ok {
		t.Fatal("consumed the last probe without SQL end proof")
	}
	window.Complete = true
	p, ok = window.page("e", 2, 0, false, 200)
	if !ok || p.More || len(p.Items) != 1 || p.Items[0].MsgSeq != 1 {
		t.Fatalf("complete end proof: %+v %t", p, ok)
	}
}

func TestHistoryWindowRefillCoalescesAndWaiterCanCancel(t *testing.T) {
	base, ctx := testSocialCache(t)
	source := &windowSource{epoch: "test", event: 1}
	started, release := make(chan struct{}), make(chan struct{})
	var reads atomic.Int32
	messages := windowMessages{metadata: func(ctx context.Context, _ uint64, _ uint64, _ bool, _ int) ([]*dto.ListMessage, error) {
		if reads.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return []*dto.ListMessage{{ConvId: 2, MsgSeq: 500}}, nil
	}}
	c, err := NewHistoryWindowCache(base.client, messages, source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	waiter, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { _, err := c.Page(waiter, source.position(), 0, 0, false, 200); done <- err }()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter cancellation: %v", err)
	}
	// The canceled caller's independent refill can still publish for other readers.
	close(release)
	if _, err := c.Page(ctx, source.position(), 0, 0, false, 200); err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 1 {
		t.Fatalf("refill not shared: %d", reads.Load())
	}
}

func TestHistoryCacheCorruptionAndRedisFailureFallBack(t *testing.T) {
	base, ctx := testSocialCache(t)
	source := &windowSource{epoch: "test", event: 1}
	var reads atomic.Int32
	messages := windowMessages{metadata: func(context.Context, uint64, uint64, bool, int) ([]*dto.ListMessage, error) {
		reads.Add(1)
		return []*dto.ListMessage{{ConvId: 2, MsgSeq: 500}}, nil
	}}
	c, err := NewHistoryWindowCache(base.client, messages, source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	if _, err := c.Page(ctx, source.position(), 0, 0, false, 200); err != nil {
		t.Fatal(err)
	}
	key := base.client.RealKey("history:window:v1:test:2")
	c.(*historyWindowCache).memory.Wait()
	c.(*historyWindowCache).memory.Clear()
	if err := base.client.Raw().Set(ctx, key, `{"Version":"00000000000000000001:00000000000000000500","Items":[],"Complete":true,"Count":1}`, 0).Err(); err != nil {
		t.Fatal(err)
	}
	p, err := c.Page(ctx, source.position(), 0, 0, false, 200)
	if err != nil || len(p.Items) != 1 || reads.Load() != 2 {
		t.Fatalf("corrupt window accepted: %v %v", p, err)
	}
	c.(*historyWindowCache).memory.Wait()
	c.(*historyWindowCache).memory.Clear()
	if err := base.client.Raw().Close(); err != nil {
		t.Fatal(err)
	}
	p, err = c.Page(ctx, source.position(), 0, 0, false, 200)
	if err != nil || len(p.Items) != 1 || reads.Load() != 3 {
		t.Fatalf("redis fallback failed: %v %v", p, err)
	}
}

func TestHistoryWindowPublicationRejectsOlderLargeVersions(t *testing.T) {
	base, ctx := testSocialCache(t)
	key := base.client.RealKey("history:window:v1:test:2")
	newer := "18446744073709551615:18446744073709551615"
	older := "18446744073709551614:18446744073709551615"
	if err := saveHistoryWindow.Run(ctx, base.client.Raw(), []string{key}, newer, `{"Version":"`+newer+`","marker":"new"}`, 60).Err(); err != nil {
		t.Fatal(err)
	}
	if err := saveHistoryWindow.Run(ctx, base.client.Raw(), []string{key}, older, `{"Version":"`+older+`","marker":"old"}`, 60).Err(); err != nil {
		t.Fatal(err)
	}
	raw, err := base.client.Raw().Get(ctx, key).Result()
	if err != nil || !strings.Contains(raw, `"marker":"new"`) {
		t.Fatalf("old refill replaced new version: %s %v", raw, err)
	}
}

func TestHistoryHashFieldsExpireIndependently(t *testing.T) {
	base, ctx := testSocialCache(t)
	var reads atomic.Int32
	var last []uint64
	messages := windowMessages{bodies: func(_ context.Context, seqs []uint64) ([]*pb.Message, error) {
		reads.Add(1)
		last = append([]uint64(nil), seqs...)
		rows := make([]*pb.Message, 0, len(seqs))
		for _, seq := range seqs {
			rows = append(rows, &pb.Message{ConvId: 2, MsgSeq: seq, ChangeSeq: 1, Body: []byte("current")})
		}
		return rows, nil
	}}
	c, err := NewMessageCache(base.client, messages)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	metadata := []*dto.ListMessage{{ConvId: 2, MsgSeq: 9, ChangeSeq: 1}, {ConvId: 2, MsgSeq: 8, ChangeSeq: 1}}
	if _, err := c.GetBatch(ctx, "hash-ttl", 2, metadata); err != nil {
		t.Fatal(err)
	}
	key := base.client.RealKey("history:body:v3:{hash-ttl:2}")
	if count, err := base.client.Raw().HLen(ctx, key).Result(); err != nil || count != 2 {
		t.Fatalf("expected one Hash with two messages: %d %v", count, err)
	}
	// Give the untouched field a short TTL, then expire only the other field.
	if err := base.client.Raw().Do(ctx, "HPEXPIRE", key, 5000, "FIELDS", 1, "8").Err(); err != nil {
		t.Fatal(err)
	}
	if err := base.client.Raw().Do(ctx, "HPEXPIREAT", key, time.Now().UnixMilli()-1, "FIELDS", 1, "9").Err(); err != nil {
		t.Fatal(err)
	}
	c.(*messageCache).memory.Wait()
	c.(*messageCache).memory.Clear()
	rows, err := c.GetBatch(ctx, "hash-ttl", 2, metadata)
	if err != nil || len(rows) != 2 || reads.Load() != 2 || len(last) != 1 || last[0] != 9 {
		t.Fatalf("field miss was not independently loaded: rows=%v reads=%d missing=%v err=%v", rows, reads.Load(), last, err)
	}
	ttls, err := base.client.Raw().Do(ctx, "HPTTL", key, "FIELDS", 2, "8", "9").Int64Slice()
	if err != nil || len(ttls) != 2 || ttls[0] <= 0 || ttls[0] > 5000 || ttls[1] < 590000 {
		t.Fatalf("read/refill extended another field TTL: %v %v", ttls, err)
	}
}

func TestHistoryMemoryTierStillChecksSourceAndOwnsProjections(t *testing.T) {
	base, ctx := testSocialCache(t)
	source := &windowSource{epoch: "local", event: 1}
	var reads atomic.Int32
	messages := windowMessages{metadata: func(context.Context, uint64, uint64, bool, int) ([]*dto.ListMessage, error) {
		reads.Add(1)
		return []*dto.ListMessage{{ConvId: 2, MsgSeq: 500, ChangeSeq: 1}}, nil
	}}
	cache, err := NewHistoryWindowCache(base.client, messages, source)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	first, err := cache.Page(ctx, source.position(), 0, 0, false, 200)
	if err != nil {
		t.Fatal(err)
	}
	cache.(*historyWindowCache).memory.Wait()
	first.Items[0].MsgSeq = 1
	if err := base.client.Raw().Close(); err != nil {
		t.Fatal(err)
	}
	local, err := cache.Page(ctx, source.position(), 0, 0, false, 200)
	if err != nil || len(local.Items) != 1 || local.Items[0].MsgSeq != 500 || reads.Load() != 1 {
		t.Fatalf("local tier did not avoid Redis or isolate values: %v %v", local, err)
	}
	source.mu.Lock()
	source.event = 2
	source.mu.Unlock()
	if _, err := cache.Page(ctx, source.position(), 0, 0, false, 200); err != nil || reads.Load() != 2 {
		t.Fatalf("local tier accepted stale source: %v reads=%d", err, reads.Load())
	}
	source.mu.Lock()
	source.event++
	source.err = errors.New("SQL source failed")
	source.mu.Unlock()
	if _, err := cache.Page(ctx, source.position(), 0, 0, false, 200); err == nil {
		t.Fatal("local tier hid authoritative SQL failure")
	}
}

func TestHistoryWindowReturnsOnlyRequestedProjectionAndProbe(t *testing.T) {
	w := historyWindow{Complete: true}
	for seq := uint64(100); seq > 0; seq-- {
		w.Items = append(w.Items, &dto.ListMessage{ConvId: 2, MsgSeq: seq})
	}
	first, ok := w.page("e", 0, 0, false, 20)
	if !ok || len(first.Items) != 20 || first.Items[19].MsgSeq != 81 || !first.More {
		t.Fatalf("backward limited window: %v %t", first, ok)
	}
	next, ok := w.page("e", 81, 0, false, 20)
	if !ok || len(next.Items) != 20 || next.Items[0].MsgSeq != 80 || !next.More {
		t.Fatalf("next limited window: %v %t", next, ok)
	}
	forward, ok := w.page("e", 0, 0, true, 20)
	if !ok || len(forward.Items) != 20 || forward.Items[0].MsgSeq != 1 || forward.Items[19].MsgSeq != 20 || !forward.More {
		t.Fatalf("forward limited window: %v %t", forward, ok)
	}
	tail, ok := w.page("e", 2, 0, false, 20)
	if !ok || len(tail.Items) != 1 || tail.Items[0].MsgSeq != 1 || tail.More {
		t.Fatalf("window end proof: %v %t", tail, ok)
	}
	first.Items[0].MsgSeq = 1
	if w.Items[0].MsgSeq != 100 {
		t.Fatal("limited page shares immutable window projections")
	}
}

// Shared loaders can finish after the request which started them was canceled.
// Closing Ristretto must serialize with both cache admission and lookups.
func TestHistoryMemoryCloseSerializesWithReadersAndLateFills(t *testing.T) {
	base, _ := testSocialCache(t)
	source := &windowSource{epoch: "close", event: 1}
	windowCache, err := NewHistoryWindowCache(base.client, windowMessages{}, source)
	if err != nil {
		t.Fatal(err)
	}
	bodyCache, err := NewMessageCache(base.client, windowMessages{})
	if err != nil {
		t.Fatal(err)
	}
	window := windowCache.(*historyWindowCache)
	body := bodyCache.(*messageCache)
	t.Cleanup(window.Close)
	t.Cleanup(body.Close)
	var workers sync.WaitGroup
	start := make(chan struct{})
	for range 8 {
		workers.Go(func() {
			<-start
			for range 200 {
				window.remember("window", &historyWindow{Version: "v1"})
				window.localWindow("window")
				body.rememberBody("body", []byte("shared immutable bytes"))
				body.cachedBody("body")
			}
		})
	}
	close(start)
	window.Close()
	body.Close()
	workers.Wait()
	window.remember("late-window", &historyWindow{})
	body.rememberBody("late-body", []byte("late"))
	if _, ok := window.localWindow("late-window"); ok {
		t.Fatal("closed window cache retained late fill")
	}
	if _, ok := body.cachedBody("late-body"); ok {
		t.Fatal("closed body cache retained late fill")
	}
}

func TestHistoryBodyFillOwnsMetadataAfterWaiterCancellation(t *testing.T) {
	base, ctx := testSocialCache(t)
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	messages := windowMessages{bodies: func(context.Context, []uint64) ([]*pb.Message, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return []*pb.Message{{ConvId: 2, MsgSeq: 5, ChangeSeq: 1}}, nil
	}}
	c, err := NewMessageCache(base.client, messages)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	metadata := []*dto.ListMessage{{ConvId: 2, MsgSeq: 5, ChangeSeq: 1}}
	cancelled, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { _, err := c.GetBatch(cancelled, "cancel-owned", 2, metadata); done <- err }()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	metadata[0].ChangeSeq = 99 // The canceled caller can now reuse its own projection.
	close(release)
	rows, err := c.GetBatch(ctx, "cancel-owned", 2, []*dto.ListMessage{{ConvId: 2, MsgSeq: 5, ChangeSeq: 1}})
	if err != nil || rows[5] == nil || rows[5].ChangeSeq != 1 {
		t.Fatalf("shared result: %v %v", rows, err)
	}
	key := base.client.RealKey("history:body:v3:{cancel-owned:2}")
	if raw, err := base.client.Raw().HGet(ctx, key, "5").Bytes(); err != nil || len(raw) == 0 || calls.Load() != 1 {
		t.Fatalf("caller mutation changed shared publication: %v calls=%d", err, calls.Load())
	}
}
