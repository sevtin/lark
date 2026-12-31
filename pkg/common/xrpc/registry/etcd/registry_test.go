package etcd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"

	"lark/pkg/common/xrpc/registry"
)

func testRegistry(t *testing.T) (*Registry, *clientv3.Client) {
	t.Helper()
	endpoints := os.Getenv("XRPC_ETCD_ENDPOINTS")
	if endpoints == "" {
		t.Skip("set XRPC_ETCD_ENDPOINTS to run against etcd")
	}
	client, err := clientv3.New(clientv3.Config{Endpoints: strings.Split(endpoints, ","), DialTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	r, err := New(client, WithNamespace(fmt.Sprintf("/xrpc-test/%d", time.Now().UnixNano())), WithTTL(2*time.Second), WithTimeout(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r, client
}

func instance(id, name string) *registry.ServiceInstance {
	return &registry.ServiceInstance{ID: id, Name: name, Endpoints: []string{"grpc://127.0.0.1:9000"}}
}

func next(t *testing.T, w registry.Watcher) []*registry.ServiceInstance {
	t.Helper()
	type result struct {
		instances []*registry.ServiceInstance
		err       error
	}
	ch := make(chan result, 1)
	go func() { instances, err := w.Next(); ch <- result{instances, err} }()
	select {
	case result := <-ch:
		if result.err != nil {
			t.Fatal(result.err)
		}
		return result.instances
	case <-time.After(5 * time.Second):
		_ = w.Stop()
		t.Fatal("watch did not deliver snapshot")
		return nil
	}
}

func TestRegistryLifecycle(t *testing.T) {
	r, client := testRegistry(t)
	ctx := context.Background()
	w, err := r.Watch(ctx, "health")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	if got := next(t, w); len(got) != 0 {
		t.Fatalf("initial snapshot: %v", got)
	}
	a, b := instance("a", "health"), instance("b", "health")
	startup, cancel := context.WithCancel(ctx)
	if err := r.Register(startup, a); err != nil {
		t.Fatal(err)
	}
	cancel() // A startup timeout must not stop heartbeat.
	if got := next(t, w); len(got) != 1 {
		t.Fatalf("addition snapshot: %v", got)
	}
	if err := r.Register(ctx, a); !errors.Is(err, ErrRegistered) {
		t.Fatalf("duplicate: %v", err)
	}
	other, err := New(client, WithNamespace(r.opts.namespace))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := other.Register(ctx, a); !errors.Is(err, ErrRegistered) {
		t.Fatalf("cross-registry duplicate: %v", err)
	}
	if err := other.Deregister(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(ctx, b); err != nil {
		t.Fatal(err)
	}
	if got := next(t, w); len(got) != 2 {
		t.Fatalf("two instances: %v", got)
	}
	if err := r.Register(ctx, instance("c", "health-extra")); err != nil {
		t.Fatal(err)
	}
	if got, err := r.GetService(ctx, "health"); err != nil || len(got) != 2 {
		t.Fatalf("service prefix isolation: %v, %v", got, err)
	}
	if err := r.Deregister(ctx, a); err != nil {
		t.Fatal(err)
	}
	if got := next(t, w); len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("removal snapshot: %v", got)
	}
	// Leave the second lease alive beyond TTL to verify independent keepalive.
	time.Sleep(3 * time.Second)
	if got, err := r.GetService(ctx, "health"); err != nil || len(got) != 1 {
		t.Fatalf("remaining lease expired: %v, %v", got, err)
	}
	if err := r.Deregister(ctx, b); err != nil {
		t.Fatal(err)
	}
	if got := next(t, w); len(got) != 0 {
		t.Fatalf("empty snapshot: %v", got)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Next(); !errors.Is(err, context.Canceled) {
		t.Fatalf("watch after Close: %v", err)
	}
	if err := r.Register(ctx, a); !errors.Is(err, ErrClosed) {
		t.Fatalf("Register after Close: %v", err)
	}
	if _, err := client.Get(ctx, r.opts.namespace, clientv3.WithPrefix()); err != nil {
		t.Fatalf("registry closed shared client: %v", err)
	}
}

func TestLeaseLossAndDeletedKeyRecover(t *testing.T) {
	r, client := testRegistry(t)
	ctx := context.Background()
	a := instance("a", "health")
	if err := r.Register(ctx, a); err != nil {
		t.Fatal(err)
	}
	key, _ := r.instanceKey(a)
	response, err := client.Get(ctx, key)
	if err != nil || len(response.Kvs) != 1 {
		t.Fatalf("initial key: %v, %v", response, err)
	}
	oldLease := clientv3.LeaseID(response.Kvs[0].Lease)
	if _, err := client.Revoke(ctx, oldLease); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	recovered := false
	for time.Now().Before(deadline) {
		response, err = client.Get(ctx, key)
		if err == nil && len(response.Kvs) == 1 && response.Kvs[0].Lease != int64(oldLease) {
			recovered = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !recovered {
		t.Fatal("lease loss did not trigger re-registration")
	}
	if _, err := client.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		response, err = client.Get(ctx, key)
		if err == nil && len(response.Kvs) == 1 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("deleted key was not repaired")
}

func TestConcurrentRegistrations(t *testing.T) {
	r, _ := testRegistry(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			service := instance(fmt.Sprint(i), "concurrent")
			if err := r.Register(context.Background(), service); err != nil {
				t.Error(err)
				return
			}
			if err := r.Deregister(context.Background(), service); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got, err := r.GetService(context.Background(), "concurrent"); err != nil || len(got) != 0 {
		t.Fatalf("leaked registrations: %v, %v", got, err)
	}
}

func TestRecoveryPreservesReplacementOwner(t *testing.T) {
	r, client := testRegistry(t)
	ctx := context.Background()
	a := instance("a", "health")
	if err := r.Register(ctx, a); err != nil {
		t.Fatal(err)
	}
	key, _ := r.instanceKey(a)
	grant, err := client.Grant(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Revoke(ctx, grant.ID)
	// Simulate a replacement installed by a different owner while the old
	// registration is still running. Neither reconciliation nor shutdown may
	// overwrite/delete it.
	if _, err := client.Put(ctx, key, "replacement", clientv3.WithLease(grant.ID)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if err := r.Deregister(ctx, a); err != nil {
		t.Fatal(err)
	}
	response, err := client.Get(ctx, key)
	if err != nil || len(response.Kvs) != 1 {
		t.Fatalf("replacement lost: %v, %v", response, err)
	}
	if string(response.Kvs[0].Value) != "replacement" || response.Kvs[0].Lease != int64(grant.ID) {
		t.Fatal("replacement overwritten")
	}
}

func TestValidation(t *testing.T) {
	if _, err := New(nil); err == nil {
		t.Fatal("accepted nil client")
	}
	for _, s := range []string{"", " ", ".", "..", "a/b", "a?b", "a#b", "a%20b", "a\x00b"} {
		if validSegment(s) {
			t.Errorf("accepted segment %q", s)
		}
	}
}

func TestMalformedRecordDoesNotBlockServiceUpdates(t *testing.T) {
	r, client := testRegistry(t)
	ctx := context.Background()
	badKey := r.serviceKey("health") + "broken"
	if _, err := client.Put(ctx, badKey, "invalid-json"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = client.Delete(ctx, badKey) })
	a := instance("a", "health")
	if err := r.Register(ctx, a); err != nil {
		t.Fatal(err)
	}
	if got, err := r.GetService(ctx, "health"); err != nil || len(got) != 1 || got[0].ID != a.ID {
		t.Fatalf("malformed record hid healthy instance: %v, %v", got, err)
	}
	w, err := r.Watch(ctx, "health")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	if got := next(t, w); len(got) != 1 {
		t.Fatalf("initial snapshot: %v", got)
	}
	if err := r.Deregister(ctx, a); err != nil {
		t.Fatal(err)
	}
	if got := next(t, w); len(got) != 0 {
		t.Fatalf("malformed record prevented removal update: %v", got)
	}
}
