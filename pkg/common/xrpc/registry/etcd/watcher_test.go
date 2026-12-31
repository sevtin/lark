package etcd

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"
	"google.golang.org/grpc/metadata"
)

type fakeKV struct {
	clientv3.KV
	get func(context.Context, string, ...clientv3.OpOption) (*clientv3.GetResponse, error)
}

func TestWatcherRecoversFromPartitionedNode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	reads := 0
	client := &clientv3.Client{
		KV: fakeKV{get: func(context.Context, string, ...clientv3.OpOption) (*clientv3.GetResponse, error) {
			reads++
			response := &clientv3.GetResponse{Header: &etcdserverpb.ResponseHeader{Revision: int64(reads)}}
			if reads == 1 {
				response.Kvs = []*mvccpb.KeyValue{{Key: []byte("/test/health/a"), Value: []byte(`{"id":"a","name":"health","endpoints":["grpc://127.0.0.1:9000"]}`)}}
			}
			return response, nil
		}},
		Watcher: fakeEtcdWatcher{watch: func(watchCtx context.Context, _ string, _ ...clientv3.OpOption) clientv3.WatchChan {
			stream := make(chan clientv3.WatchResponse, 1)
			md, _ := metadata.FromOutgoingContext(watchCtx)
			// A partitioned etcd member terminates a require-leader watch.
			// Without this option the stream can stay open without events,
			// hiding removals that have been committed by the majority.
			if values := md.Get(rpctypes.MetadataRequireLeaderKey); len(values) == 1 && values[0] == rpctypes.MetadataHasLeader && reads == 1 {
				stream <- clientv3.WatchResponse{Canceled: true}
			}
			return stream
		}},
	}
	r := &Registry{client: client, ctx: ctx, opts: options{namespace: "/test", timeout: 50 * time.Millisecond}}
	w, err := r.Watch(ctx, "health")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	if got, err := w.Next(); err != nil || len(got) != 1 {
		t.Fatalf("initial snapshot: %v, %v", got, err)
	}
	if _, err := w.Next(); err == nil {
		t.Fatal("watch termination was not reported")
	}
	if got, err := w.Next(); err != nil || len(got) != 0 {
		t.Fatalf("watch stuck with stale instance on partitioned member: %v, %v", got, err)
	}
}

func (kv fakeKV) Get(ctx context.Context, key string, opts ...clientv3.OpOption) (*clientv3.GetResponse, error) {
	return kv.get(ctx, key, opts...)
}

type fakeEtcdWatcher struct {
	clientv3.Watcher
	watch func(context.Context, string, ...clientv3.OpOption) clientv3.WatchChan
}

func (w fakeEtcdWatcher) Watch(ctx context.Context, key string, opts ...clientv3.OpOption) clientv3.WatchChan {
	return w.watch(ctx, key, opts...)
}

func TestWatcherRevisionRecoveryAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reads := 0
	var streams []chan clientv3.WatchResponse
	var watchContexts []context.Context
	client := &clientv3.Client{
		KV: fakeKV{get: func(requestCtx context.Context, key string, opts ...clientv3.OpOption) (*clientv3.GetResponse, error) {
			reads++
			if key != "/test/health/" || string(clientv3.OpGet(key, opts...).RangeBytes()) != "/test/health0" {
				t.Fatalf("incorrect service prefix: %q", key)
			}
			if _, ok := requestCtx.Deadline(); !ok {
				t.Fatal("snapshot has no deadline")
			}
			if reads == 2 {
				return nil, errors.New("temporary read failure")
			}
			return &clientv3.GetResponse{
				Header: &etcdserverpb.ResponseHeader{Revision: int64(reads * 10)},
				Kvs:    []*mvccpb.KeyValue{{Key: []byte("/test/health/a"), Value: []byte(`{"id":"a","name":"health","endpoints":["grpc://127.0.0.1:9000"]}`)}},
			}, nil
		}},
		Watcher: fakeEtcdWatcher{watch: func(watchCtx context.Context, key string, opts ...clientv3.OpOption) clientv3.WatchChan {
			if got := clientv3.OpGet(key, opts...).Rev(); got != int64(reads*10+1) {
				t.Fatalf("watch revision %d after read %d", got, reads)
			}
			stream := make(chan clientv3.WatchResponse, 1)
			streams = append(streams, stream)
			watchContexts = append(watchContexts, watchCtx)
			return stream
		}},
	}
	r := &Registry{client: client, ctx: ctx, opts: options{namespace: "/test", timeout: 50 * time.Millisecond}}
	w, err := r.Watch(ctx, "health")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	if got, err := w.Next(); err != nil || len(got) != 1 {
		t.Fatalf("initial snapshot: %v, %v", got, err)
	}
	streams[0] <- clientv3.WatchResponse{Events: []*clientv3.Event{{Type: mvccpb.PUT}}}
	if _, err := w.Next(); err == nil {
		t.Fatal("read failure not reported")
	}
	if watchContexts[0].Err() == nil {
		t.Fatal("old watch not canceled")
	}
	if got, err := w.Next(); err != nil || len(got) != 1 {
		t.Fatalf("read failure did not retry snapshot: %v, %v", got, err)
	}
	streams[1] <- clientv3.WatchResponse{Events: []*clientv3.Event{{Type: mvccpb.PUT}}}
	if got, err := w.Next(); err != nil || len(got) != 1 {
		t.Fatalf("updated snapshot: %v, %v", got, err)
	}
	if len(streams) != 2 || watchContexts[1].Err() != nil {
		t.Fatal("normal updates must reuse the established watch")
	}
	streams[1] <- clientv3.WatchResponse{Canceled: true, CompactRevision: 31}
	if _, err := w.Next(); !errors.Is(err, rpctypes.ErrCompacted) {
		t.Fatalf("compaction error not reported: %v", err)
	}
	if got, err := w.Next(); err != nil || len(got) != 1 {
		t.Fatalf("compaction did not resnapshot: %v, %v", got, err)
	}
	if len(streams) != 3 || watchContexts[1].Err() == nil {
		t.Fatal("compacted watch not replaced")
	}
	done := make(chan error, 1)
	go func() { _, err := w.Next(); done <- err }()
	_ = w.Stop()
	_ = w.Stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Next after Stop: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Stop did not unblock Next")
	}
}
