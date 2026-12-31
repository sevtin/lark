package discovery

import (
	"context"
	"errors"
	"net/url"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc/resolver"

	"lark/pkg/common/xrpc/registry"
)

func TestEndpoints(t *testing.T) {
	got := endpoints([]*registry.ServiceInstance{
		nil,
		{Endpoints: []string{"http://127.0.0.1:80", "grpc://a:9000", "grpc://[::1]:9001", "grpc://a:9000"}},
		{Endpoints: []string{"grpc://user@a:9000", "grpc://a", "grpc://a:0", "grpc://a:65536", "grpc://a:abc", "grpc://a:9000/path", "grpc://a:9000#fragment", "bad%url"}},
		{Endpoints: []string{"grpc://a:9000"}}, // Duplicate records must not add weight.
		{Endpoints: []string{"grpc://b:9000"}},
	})
	want := []resolver.Endpoint{
		{Addresses: []resolver.Address{{Addr: "a:9000"}, {Addr: "[::1]:9001"}}},
		{Addresses: []resolver.Address{{Addr: "b:9000"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

type fakeDiscovery struct {
	registry.Discovery
	watch func(context.Context, string) (registry.Watcher, error)
}

func (d fakeDiscovery) Watch(ctx context.Context, name string) (registry.Watcher, error) {
	return d.watch(ctx, name)
}

type fakeWatcher struct {
	ctx   context.Context
	calls atomic.Int32
}

func (w *fakeWatcher) Next() ([]*registry.ServiceInstance, error) {
	if w.calls.Add(1) == 1 {
		return nil, nil
	}
	<-w.ctx.Done()
	return nil, w.ctx.Err()
}
func (*fakeWatcher) Stop() error { return nil }

type fakeConn struct {
	resolver.ClientConn
	errs   chan error
	states chan resolver.State
}

func (c fakeConn) ReportError(err error)              { c.errs <- err }
func (c fakeConn) UpdateState(s resolver.State) error { c.states <- s; return nil }

func TestWatchCreationRetriesAndCloseCancels(t *testing.T) {
	var calls atomic.Int32
	d := fakeDiscovery{watch: func(ctx context.Context, name string) (registry.Watcher, error) {
		if name != "health" {
			t.Errorf("unexpected service %q", name)
		}
		if calls.Add(1) == 1 {
			return nil, errors.New("registry unavailable")
		}
		return &fakeWatcher{ctx: ctx}, nil
	}}
	cc := fakeConn{errs: make(chan error, 4), states: make(chan resolver.State, 4)}
	u, _ := url.Parse("discovery:///health")
	r, err := NewBuilder(d).Build(resolver.Target{URL: *u}, cc, resolver.BuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	select {
	case <-cc.errs:
	case <-time.After(time.Second):
		t.Fatal("creation failure not reported")
	}
	select {
	case state := <-cc.states:
		if len(state.Endpoints) != 0 || len(state.Addresses) != 0 {
			t.Fatal("expected empty snapshot")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("watch creation was not retried")
	}
	done := make(chan struct{})
	go func() { r.Close(); r.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Close did not cancel Next")
	}
}
