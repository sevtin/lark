package cache

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestActivityPageCacheIsolatesCursorAndDoesNotShareMutableRows(t *testing.T) {
	base, ctx := testSocialCache(t)
	cache := NewConversationActivityPageCache(base.client).(*conversationActivityPageCache)
	var builds atomic.Int64
	loader := func(context.Context) (*ActivityPage, error) {
		builds.Add(1)
		return &ActivityPage{IDs: []uint64{9007199254740993}, NextCursor: "100:9007199254740993"}, nil
	}
	page, err := cache.LoadOrBuild(ctx, 42, "", 50, loader)
	if err != nil || len(page.IDs) != 1 {
		t.Fatalf("first page: %+v %v", page, err)
	}
	page.IDs[0] = 1
	page, err = cache.LoadOrBuild(ctx, 42, "", 50, loader)
	if err != nil || page.IDs[0] != 9007199254740993 || builds.Load() != 1 {
		t.Fatalf("hot page reused mutable data: %+v builds=%d err=%v", page, builds.Load(), err)
	}
	for _, key := range []struct {
		uid    int64
		cursor string
		limit  int
	}{{43, "", 50}, {42, "100:1", 50}, {42, "", 500}} {
		if _, err := cache.LoadOrBuild(ctx, key.uid, key.cursor, key.limit, loader); err != nil {
			t.Fatal(err)
		}
	}
	if builds.Load() != 4 {
		t.Fatalf("cross-user, cursor or limit cache collision: builds=%d", builds.Load())
	}
	if ttl := base.client.Raw().PTTL(ctx, cache.key(42, "", 50)).Val(); ttl <= 0 || ttl > activityPageTTL {
		t.Fatalf("unexpected activity page TTL: %v", ttl)
	}
	if err := base.client.Raw().Del(ctx, cache.key(42, "", 50)).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.LoadOrBuild(ctx, 42, "", 50, loader); err != nil || builds.Load() != 5 {
		t.Fatalf("expired page did not rebuild: builds=%d err=%v", builds.Load(), err)
	}
}

func TestActivityPageCacheCoalescesColdRequests(t *testing.T) {
	base, ctx := testSocialCache(t)
	cache := NewConversationActivityPageCache(base.client)
	started, release := make(chan struct{}), make(chan struct{})
	var builds atomic.Int64
	loader := func(context.Context) (*ActivityPage, error) {
		if builds.Add(1) == 1 {
			close(started)
		}
		<-release
		return &ActivityPage{IDs: []uint64{1}, NextCursor: "100:1"}, nil
	}
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			page, err := cache.LoadOrBuild(ctx, 42, "", 50, loader)
			if err != nil || len(page.IDs) != 1 {
				t.Errorf("coalesced page: %+v %v", page, err)
			}
		})
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("cold page build did not start")
	}
	close(release)
	group.Wait()
	if builds.Load() != 1 {
		t.Fatalf("cold requests built the same order %d times", builds.Load())
	}
}
