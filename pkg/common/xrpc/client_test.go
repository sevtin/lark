package xrpc_test

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	"lark/pkg/common/xrpc"
	"lark/pkg/common/xrpc/registry"
)

type discovery struct {
	updates chan []*registry.ServiceInstance
}

func (d *discovery) GetService(context.Context, string) ([]*registry.ServiceInstance, error) {
	panic("unexpected GetService")
}
func (d *discovery) Watch(ctx context.Context, _ string) (registry.Watcher, error) {
	ctx, cancel := context.WithCancel(ctx)
	return &watcher{ctx: ctx, cancel: cancel, updates: d.updates}, nil
}

type watcher struct {
	ctx     context.Context
	cancel  context.CancelFunc
	updates chan []*registry.ServiceInstance
}

func (w *watcher) Stop() error { w.cancel(); return nil }
func (w *watcher) Next() ([]*registry.ServiceInstance, error) {
	select {
	case <-w.ctx.Done():
		return nil, w.ctx.Err()
	case instances := <-w.updates:
		return instances, nil
	}
}

func startHealth(t *testing.T, state healthpb.HealthCheckResponse_ServingStatus) string {
	t.Helper()
	address, _ := startHealthEndpoint(t, state)
	return address
}

func startHealthEndpoint(t *testing.T, state healthpb.HealthCheckResponse_ServingStatus) (string, func()) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := grpc.NewServer()
	h := health.NewServer()
	h.SetServingStatus("", state)
	healthpb.RegisterHealthServer(s, h)
	go func() { _ = s.Serve(lis) }()
	t.Cleanup(s.Stop)
	return "grpc://" + lis.Addr().String(), s.Stop
}

func TestMultiEndpointInstancesHaveEqualBalancingWeight(t *testing.T) {
	d := &discovery{updates: make(chan []*registry.ServiceInstance, 1)}
	d.updates <- []*registry.ServiceInstance{
		{ID: "a", Name: "health", Endpoints: []string{startHealth(t, healthpb.HealthCheckResponse_SERVING), startHealth(t, healthpb.HealthCheckResponse_SERVING)}},
		{ID: "b", Name: "health", Endpoints: []string{startHealth(t, healthpb.HealthCheckResponse_NOT_SERVING)}},
	}
	conn, err := xrpc.NewClient("health", d, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := healthpb.NewHealthClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	seen := make(map[healthpb.HealthCheckResponse_ServingStatus]bool)
	for len(seen) != 2 && ctx.Err() == nil {
		response, err := client.Check(ctx, &healthpb.HealthCheckRequest{}, grpc.WaitForReady(true))
		if err != nil {
			t.Fatal(err)
		}
		seen[response.Status] = true
	}
	counts := make(map[healthpb.HealthCheckResponse_ServingStatus]int)
	for i := 0; i < 300; i++ {
		response, err := client.Check(ctx, &healthpb.HealthCheckRequest{})
		if err != nil {
			t.Fatal(err)
		}
		counts[response.Status]++
	}
	if got := counts[healthpb.HealthCheckResponse_SERVING]; got < 130 || got > 170 {
		t.Fatalf("multi-address instance received extra weight: a=%d, b=%d", got, counts[healthpb.HealthCheckResponse_NOT_SERVING])
	}
}

func TestMultiEndpointInstanceFailsOverToBackup(t *testing.T) {
	primary, stopPrimary := startHealthEndpoint(t, healthpb.HealthCheckResponse_SERVING)
	backup := startHealth(t, healthpb.HealthCheckResponse_NOT_SERVING)
	d := &discovery{updates: make(chan []*registry.ServiceInstance, 1)}
	d.updates <- []*registry.ServiceInstance{{ID: "a", Name: "health", Endpoints: []string{primary, backup}}}
	conn, err := xrpc.NewClient("health", d, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := healthpb.NewHealthClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.Check(ctx, &healthpb.HealthCheckRequest{}, grpc.WaitForReady(true)); err != nil {
		t.Fatal(err)
	}
	stopPrimary()
	for ctx.Err() == nil {
		response, err := client.Check(ctx, &healthpb.HealthCheckRequest{}, grpc.WaitForReady(true))
		if err == nil && response.Status == healthpb.HealthCheckResponse_NOT_SERVING {
			return
		}
		if err != nil && ctx.Err() != nil {
			break
		}
	}
	t.Fatal("instance did not reconnect using its backup address")
}

func TestDiscoveryBalancesAndRemovesInstances(t *testing.T) {
	a := &registry.ServiceInstance{ID: "a", Name: "health", Endpoints: []string{startHealth(t, healthpb.HealthCheckResponse_SERVING)}}
	b := &registry.ServiceInstance{ID: "b", Name: "health", Endpoints: []string{startHealth(t, healthpb.HealthCheckResponse_NOT_SERVING)}}
	d := &discovery{updates: make(chan []*registry.ServiceInstance, 8)}
	d.updates <- []*registry.ServiceInstance{a, b}
	conn, err := xrpc.NewClient("health", d, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := healthpb.NewHealthClient(conn)
	check := func() (healthpb.HealthCheckResponse_ServingStatus, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		response, err := client.Check(ctx, &healthpb.HealthCheckRequest{})
		if err != nil {
			return 0, err
		}
		return response.Status, nil
	}
	seen := map[healthpb.HealthCheckResponse_ServingStatus]bool{}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(seen) < 2 {
		if state, err := check(); err == nil {
			seen[state] = true
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(seen) != 2 {
		t.Fatalf("round_robin did not reach both servers: %v", seen)
	}
	d.updates <- []*registry.ServiceInstance{a}
	deadline = time.Now().Add(5 * time.Second)
	consecutive := 0
	for time.Now().Before(deadline) && consecutive < 10 {
		state, err := check()
		if err == nil && state == healthpb.HealthCheckResponse_SERVING {
			consecutive++
		} else {
			consecutive = 0
		}
		time.Sleep(10 * time.Millisecond)
	}
	if consecutive != 10 {
		t.Fatal("removed instance still receives calls")
	}
	d.updates <- nil
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := check(); status.Code(err) == codes.Unavailable {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := check(); status.Code(err) != codes.Unavailable {
		t.Fatalf("empty discovery must fail calls: %v", err)
	}
	d.updates <- []*registry.ServiceInstance{b}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if state, err := check(); err == nil && state == healthpb.HealthCheckResponse_NOT_SERVING {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("connection did not recover after new instance appeared")
}

func TestConnectionsUseIndependentRegistries(t *testing.T) {
	var wg sync.WaitGroup
	for _, state := range []healthpb.HealthCheckResponse_ServingStatus{healthpb.HealthCheckResponse_SERVING, healthpb.HealthCheckResponse_NOT_SERVING} {
		d := &discovery{updates: make(chan []*registry.ServiceInstance, 1)}
		d.updates <- []*registry.ServiceInstance{{Name: "same-name", Endpoints: []string{startHealth(t, state)}}}
		conn, err := xrpc.NewClient("same-name", d, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			response, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{}, grpc.WaitForReady(true))
			if err != nil {
				t.Error(err)
				return
			}
			if response.Status != state {
				t.Errorf("registry cross-talk: got %v, want %v", response.Status, state)
			}
		}()
	}
	wg.Wait()
}

func TestNewClientValidation(t *testing.T) {
	for _, name := range []string{"", " ", ".", "..", "a/b", "a?b", "a#b", "a%20b", "a\x00b"} {
		if conn, err := xrpc.NewClient(name, &discovery{}); err == nil {
			conn.Close()
			t.Errorf("accepted %q", name)
		}
	}
	if conn, err := xrpc.NewClient("service", nil); err == nil {
		conn.Close()
		t.Fatal("accepted nil discovery")
	}
	if conn, err := xrpc.NewClient("service", &discovery{}); err == nil {
		conn.Close()
		t.Fatal("transport credentials should be explicit")
	}
}
