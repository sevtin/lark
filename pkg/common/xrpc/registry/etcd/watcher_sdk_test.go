package etcd

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pb "go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"
	"google.golang.org/grpc"

	"lark/pkg/common/xrpc/registry"
)

// Use the real SDK: unlike a preallocated fake WatchChan, its Watch call waits
// for the server's creation acknowledgement before returning the channel.
type watchTestServer struct {
	pb.UnimplementedKVServer
	pb.UnimplementedWatchServer
	ack      chan struct{}
	started  chan struct{}
	events   chan *pb.WatchResponse
	once     sync.Once
	creates  atomic.Int32
	revision atomic.Int64
	present  atomic.Bool
}

func (s *watchTestServer) Range(context.Context, *pb.RangeRequest) (*pb.RangeResponse, error) {
	response := &pb.RangeResponse{Header: &pb.ResponseHeader{Revision: s.revision.Load()}}
	if s.present.Load() {
		response.Kvs = []*mvccpb.KeyValue{{Key: []byte("/watch-test/health/a"), Value: []byte(`{"id":"a","name":"health","endpoints":["grpc://127.0.0.1:9000"]}`)}}
	}
	return response, nil
}

func (s *watchTestServer) Watch(stream pb.Watch_WatchServer) error {
	if _, err := stream.Recv(); err != nil {
		return err
	}
	s.creates.Add(1)
	s.once.Do(func() { close(s.started) })
	select {
	case <-stream.Context().Done():
		return stream.Context().Err()
	case <-s.ack:
	}
	if err := stream.Send(&pb.WatchResponse{Header: &pb.ResponseHeader{Revision: s.revision.Load()}, Created: true, WatchId: 1}); err != nil {
		return err
	}
	for {
		select {
		case <-stream.Context().Done():
			return stream.Context().Err()
		case event := <-s.events:
			if err := stream.Send(event); err != nil {
				return err
			}
		}
	}
}

func newWatchTestServer(t *testing.T, timeout time.Duration) (*watchTestServer, *Registry) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	backend := &watchTestServer{ack: make(chan struct{}), started: make(chan struct{}), events: make(chan *pb.WatchResponse, 1)}
	backend.revision.Store(1)
	backend.present.Store(true)
	pb.RegisterKVServer(server, backend)
	pb.RegisterWatchServer(server, backend)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	client, err := clientv3.New(clientv3.Config{Endpoints: []string{listener.Addr().String()}, DialTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	r, err := New(client, WithNamespace("/watch-test"), WithTimeout(timeout))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return backend, r
}

type watchResult struct {
	instances []*registry.ServiceInstance
	err       error
}

func nextAsync(w registry.Watcher) <-chan watchResult {
	result := make(chan watchResult, 1)
	go func() {
		instances, err := w.Next()
		result <- watchResult{instances: instances, err: err}
	}()
	return result
}

func awaitWatchResult(t *testing.T, result <-chan watchResult) watchResult {
	t.Helper()
	select {
	case got := <-result:
		return got
	case <-time.After(2 * time.Second):
		t.Fatal("Next did not return after watch creation timeout/cancellation")
		return watchResult{}
	}
}

func TestWatchCreationTimeoutAndCancellation(t *testing.T) {
	for _, stop := range []bool{false, true} {
		name := "deadline"
		if stop {
			name = "stop"
		}
		t.Run(name, func(t *testing.T) {
			timeout := 100 * time.Millisecond
			if stop {
				timeout = time.Second
			}
			backend, r := newWatchTestServer(t, timeout)
			w, err := r.Watch(context.Background(), "health")
			if err != nil {
				t.Fatal(err)
			}
			defer w.Stop()
			result := nextAsync(w)
			select {
			case <-backend.started:
			case <-time.After(time.Second):
				t.Fatal("watch creation did not reach the server")
			}
			want := context.DeadlineExceeded
			if stop {
				_ = w.Stop()
				want = context.Canceled
			}
			got := awaitWatchResult(t, result)
			if !errors.Is(got.err, want) || got.instances != nil {
				t.Fatalf("creation failure returned a successful snapshot: %v, %v; want %v", got.instances, got.err, want)
			}
		})
	}
}

func TestEstablishedWatchOutlivesCreationTimeoutAndReusesStream(t *testing.T) {
	const timeout = 100 * time.Millisecond
	backend, r := newWatchTestServer(t, timeout)
	close(backend.ack)
	w, err := r.Watch(context.Background(), "health")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	if got := awaitWatchResult(t, nextAsync(w)); got.err != nil || len(got.instances) != 1 {
		t.Fatalf("initial snapshot: %v, %v", got.instances, got.err)
	}
	update := nextAsync(w)
	select {
	case got := <-update:
		t.Fatalf("established watch ended without an event: %v", got.err)
	case <-time.After(2 * timeout):
	}
	backend.present.Store(false)
	backend.revision.Store(2)
	backend.events <- &pb.WatchResponse{
		Header: &pb.ResponseHeader{Revision: 2}, WatchId: 1,
		Events: []*mvccpb.Event{{Type: mvccpb.DELETE, Kv: &mvccpb.KeyValue{Key: []byte("/watch-test/health/a"), ModRevision: 2}}},
	}
	if got := awaitWatchResult(t, update); got.err != nil || len(got.instances) != 0 {
		t.Fatalf("removal update: %v, %v", got.instances, got.err)
	}
	if got := backend.creates.Load(); got != 1 {
		t.Fatalf("normal event recreated the watch: %d creations", got)
	}
	stopped := nextAsync(w)
	_ = w.Stop()
	if got := awaitWatchResult(t, stopped); !errors.Is(got.err, context.Canceled) {
		t.Fatalf("stopped watch result: %v", got.err)
	}
}
