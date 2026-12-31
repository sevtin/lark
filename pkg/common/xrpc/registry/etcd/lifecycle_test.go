package etcd

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
)

type lifecycleLease struct {
	clientv3.Lease
	ids    atomic.Int64
	revoke func(context.Context, clientv3.LeaseID) error
}

func (l *lifecycleLease) Grant(context.Context, int64) (*clientv3.LeaseGrantResponse, error) {
	return &clientv3.LeaseGrantResponse{ID: clientv3.LeaseID(l.ids.Add(1))}, nil
}

func (l *lifecycleLease) Revoke(ctx context.Context, id clientv3.LeaseID) (*clientv3.LeaseRevokeResponse, error) {
	return &clientv3.LeaseRevokeResponse{}, l.revoke(ctx, id)
}

func (*lifecycleLease) KeepAlive(context.Context, clientv3.LeaseID) (<-chan *clientv3.LeaseKeepAliveResponse, error) {
	return make(chan *clientv3.LeaseKeepAliveResponse), nil
}

type lifecycleKV struct {
	clientv3.KV
	commit func(context.Context, string) error
}

func (kv lifecycleKV) Txn(ctx context.Context) clientv3.Txn {
	return &lifecycleTxn{ctx: ctx, commit: kv.commit}
}

type lifecycleTxn struct {
	ctx    context.Context
	key    string
	commit func(context.Context, string) error
}

func (t *lifecycleTxn) If(...clientv3.Cmp) clientv3.Txn { return t }
func (t *lifecycleTxn) Then(ops ...clientv3.Op) clientv3.Txn {
	t.key = string(ops[0].KeyBytes())
	return t
}
func (t *lifecycleTxn) Else(...clientv3.Op) clientv3.Txn { return t }
func (t *lifecycleTxn) Commit() (*clientv3.TxnResponse, error) {
	return &clientv3.TxnResponse{Succeeded: true}, t.commit(t.ctx, t.key)
}

func lifecycleRegistry(t *testing.T, lease *lifecycleLease, commit func(context.Context, string) error) *Registry {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &Registry{
		client: &clientv3.Client{KV: lifecycleKV{commit: commit}, Lease: lease},
		ctx:    ctx, cancel: cancel,
		opts:          options{namespace: "/test", timeout: 2 * time.Second, ttl: 2 * time.Second},
		registrations: make(map[string]*registration),
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r
}

func awaitResult(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(500 * time.Millisecond):
		t.Fatal("operation blocked on unrelated network cleanup")
		return nil
	}
}

func TestStartupDeadlineDoesNotWaitForCleanupOrBlockOtherInstances(t *testing.T) {
	cleanupStarted := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	lease := &lifecycleLease{revoke: func(ctx context.Context, id clientv3.LeaseID) error {
		if id != 1 {
			return nil
		}
		close(cleanupStarted)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	r := lifecycleRegistry(t, lease, func(ctx context.Context, key string) error {
		if key == "/test/health/slow" {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- r.Register(ctx, instance("slow", "health")) }()
	if err := awaitResult(t, result); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("startup result: %v", err)
	}
	select {
	case <-cleanupStarted:
	case <-time.After(time.Second):
		t.Fatal("failed startup did not schedule lease cleanup")
	}
	if err := r.Register(context.Background(), instance("slow", "health")); !errors.Is(err, ErrRegistered) {
		t.Fatalf("cleanup lost reservation: %v", err)
	}
	go func() { result <- r.Register(context.Background(), instance("fast", "health")) }()
	if err := awaitResult(t, result); err != nil {
		t.Fatal(err)
	}
	go func() { result <- r.Deregister(context.Background(), instance("fast", "health")) }()
	if err := awaitResult(t, result); err != nil {
		t.Fatal(err)
	}
}

func TestDeregisterDeadlineWhileCleanupContinues(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	r := lifecycleRegistry(t, &lifecycleLease{revoke: func(ctx context.Context, _ clientv3.LeaseID) error {
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}, func(context.Context, string) error { return nil })
	a := instance("a", "health")
	if err := r.Register(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- r.Deregister(ctx, a) }()
	if err := awaitResult(t, result); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deregister result: %v", err)
	}
	if err := r.Register(context.Background(), a); !errors.Is(err, ErrRegistered) {
		t.Fatalf("cleanup released reservation early: %v", err)
	}
}

func TestCloseCancelsStartupAndConcurrentCloseWaitsForCleanup(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	r := lifecycleRegistry(t, &lifecycleLease{revoke: func(ctx context.Context, _ clientv3.LeaseID) error {
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}, func(ctx context.Context, _ string) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	})
	startup := make(chan error, 1)
	go func() { startup <- r.Register(context.Background(), instance("a", "health")) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("startup did not begin")
	}
	closed := make(chan error, 2)
	go func() { closed <- r.Close() }()
	if err := awaitResult(t, startup); !errors.Is(err, context.Canceled) {
		t.Fatalf("startup after Close: %v", err)
	}
	if err := r.Register(context.Background(), instance("b", "health")); !errors.Is(err, ErrClosed) {
		t.Fatalf("Register while closing: %v", err)
	}
	go func() { closed <- r.Close() }()
	select {
	case <-closed:
		t.Fatal("Close returned before lease cleanup completed")
	case <-time.After(20 * time.Millisecond):
	}
	// Signal without closing: the deferred close releases any waiter on failure.
	release <- struct{}{}
	for i := 0; i < 2; i++ {
		if err := awaitResult(t, closed); err != nil {
			t.Fatal(err)
		}
	}
}
