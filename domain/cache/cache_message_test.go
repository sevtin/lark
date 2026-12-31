package cache

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lark/domain/repo"
	pb "lark/pkg/proto/pb_msg"
)

type changingMessage struct {
	repo.MessageRepository
	version    atomic.Uint64
	loads      atomic.Int32
	oldStarted chan struct{}
	releaseOld chan struct{}
}

func (r *changingMessage) State(_ context.Context, convID uint64, seq uint64) (*pb.Message, error) {
	return &pb.Message{ConvId: convID, MsgSeq: seq, ChangeSeq: r.version.Load()}, nil
}

func (r *changingMessage) Get(ctx context.Context, convID uint64, seq uint64) (*pb.Message, error) {
	r.loads.Add(1)
	version := r.version.Load()
	if version == 1 {
		close(r.oldStarted)
		select {
		case <-r.releaseOld:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &pb.Message{ConvId: convID, MsgSeq: seq, ChangeSeq: version}, nil
}

func TestMessageGetDoesNotJoinAnOlderVersionLoad(t *testing.T) {
	t.Run("empty cache", func(t *testing.T) { checkOverlappingMessageLoads(t, false) })
	t.Run("stale cache", func(t *testing.T) { checkOverlappingMessageLoads(t, true) })
}

func checkOverlappingMessageLoads(t *testing.T, seedCache bool) {
	t.Helper()
	base, _ := testSocialCache(t)
	messages := &changingMessage{oldStarted: make(chan struct{}), releaseOld: make(chan struct{})}
	bodies, err := NewMessageCache(base.client, messages)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bodies.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var initialLoads int32
	if seedCache {
		if _, err := bodies.Get(ctx, 2, 7); err != nil {
			t.Fatal(err)
		}
		initialLoads = 1
	}
	messages.version.Store(1)
	oldDone := make(chan struct{})
	go func() {
		defer close(oldDone)
		_, _ = bodies.Get(t.Context(), 2, 7)
	}()
	release := sync.OnceFunc(func() { close(messages.releaseOld) })
	defer func() {
		release()
		<-oldDone
	}()
	select {
	case <-messages.oldStarted:
	case <-ctx.Done():
		t.Fatal("old message load did not start")
	}
	messages.version.Store(2)

	current, err := bodies.Get(ctx, 2, 7)
	if err != nil || current.GetChangeSeq() != 2 {
		t.Fatalf("newer state must use a separate load, got %v: %v", current, err)
	}

	release()
	select {
	case <-oldDone:
	case <-ctx.Done():
		t.Fatal("old message load did not finish")
	}
	cached, err := bodies.Get(ctx, 2, 7)
	if err != nil || cached.GetChangeSeq() != 2 || messages.loads.Load() != initialLoads+2 {
		t.Fatalf("late load displaced the cached version: got %v, error %v, body loads %d", cached, err, messages.loads.Load())
	}
}
