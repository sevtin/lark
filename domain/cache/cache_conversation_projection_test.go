package cache

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
)

func TestConversationProjectionCoalescesAndChecksExactVersions(t *testing.T) {
	base, ctx := testSocialCache(t)
	c := NewConversationProjectionCache(base.client)
	key := ConversationProjectionKey{ConvID: 9007199254740993, Version: "v1"}
	var calls atomic.Int64
	var wg sync.WaitGroup
	release := make(chan struct{})
	for range 20 {
		wg.Go(func() {
			values, err := c.LoadBatch(ctx, 42, []ConversationProjectionKey{key}, func(context.Context, []ConversationProjectionKey) (map[uint64]*ConversationProjection, error) {
				calls.Add(1)
				<-release
				return map[uint64]*ConversationProjection{key.ConvID: {Version: "v1", LastSeq: 8}}, nil
			})
			value := values[key.ConvID]
			if err != nil || value == nil || value.LastSeq != 8 {
				t.Errorf("load: %v %v", value, err)
			}
			if value != nil {
				value.LastSeq = 999
			}
		})
	}
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("duplicate projection work: %d", calls.Load())
	}
	values, err := c.ReadBatch(ctx, 42, []ConversationProjectionKey{key})
	if err != nil || values[key.ConvID].LastSeq != 8 {
		t.Fatalf("mutable projection shared: %v %v", values, err)
	}
	changed := ConversationProjectionKey{ConvID: key.ConvID, Version: "v2"}
	if values, err := c.ReadBatch(ctx, 42, []ConversationProjectionKey{changed}); err != nil || len(values) != 0 {
		t.Fatalf("old version returned: %v %v", values, err)
	}
	if values, err := c.ReadBatch(ctx, 43, []ConversationProjectionKey{key}); err != nil || len(values) != 0 {
		t.Fatalf("cross-user projection returned: %v %v", values, err)
	}
}

func TestConversationProjectionCancellationDoesNotCancelOtherWaiters(t *testing.T) {
	base, ctx := testSocialCache(t)
	c := NewConversationProjectionCache(base.client)
	cancelled, cancel := context.WithCancel(ctx)
	started, release := make(chan struct{}), make(chan struct{})
	key := ConversationProjectionKey{ConvID: 9, Version: "v1"}
	var calls atomic.Int64
	loader := func(context.Context, []ConversationProjectionKey) (map[uint64]*ConversationProjection, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return map[uint64]*ConversationProjection{key.ConvID: {Version: key.Version}}, nil
	}
	first := make(chan error, 1)
	go func() { _, err := c.LoadBatch(cancelled, 42, []ConversationProjectionKey{key}, loader); first <- err }()
	<-started
	cancel()
	if err := <-first; err != context.Canceled {
		t.Fatalf("cancel: %v", err)
	}
	close(release)
	if _, err := c.LoadBatch(ctx, 42, []ConversationProjectionKey{key}, loader); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("shared recovery cancelled: %d", calls.Load())
	}
}

func TestConversationProjectionBatchOnlyLoadsMissesAndRejectsIncompletePublication(t *testing.T) {
	base, ctx := testSocialCache(t)
	c := NewConversationProjectionCache(base.client)
	keys := []ConversationProjectionKey{{ConvID: 1, Version: "a"}, {ConvID: 2, Version: "b"}}
	_, err := c.LoadBatch(ctx, 42, keys[:1], func(context.Context, []ConversationProjectionKey) (map[uint64]*ConversationProjection, error) {
		return map[uint64]*ConversationProjection{keys[0].ConvID: {Version: "a", LastSeq: 7}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	values, err := c.LoadBatch(ctx, 42, keys, func(_ context.Context, missing []ConversationProjectionKey) (map[uint64]*ConversationProjection, error) {
		if len(missing) != 1 || missing[0].ConvID != 2 {
			t.Errorf("loaded cached keys: %v", missing)
		}
		return map[uint64]*ConversationProjection{2: {Version: "b", LastSeq: 8}}, nil
	})
	if err != nil || values[1].LastSeq != 7 || values[2].LastSeq != 8 {
		t.Fatalf("partial hit: %v %v", values, err)
	}
	bad := []ConversationProjectionKey{{ConvID: 3, Version: "c"}, {ConvID: 4, Version: "d"}}
	if _, err := c.LoadBatch(ctx, 42, bad, func(context.Context, []ConversationProjectionKey) (map[uint64]*ConversationProjection, error) {
		return map[uint64]*ConversationProjection{3: {Version: "c"}}, nil
	}); err == nil {
		t.Fatal("incomplete batch accepted")
	}
	if values, err := c.ReadBatch(ctx, 42, bad); err != nil || len(values) != 0 {
		t.Fatalf("incomplete batch published: %v %v", values, err)
	}
}
