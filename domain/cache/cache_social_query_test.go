package cache

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lark/pkg/common/xredis"
	"lark/pkg/conf"
)

func testSocialCache(t testing.TB) (*socialQueryCache, context.Context) {
	t.Helper()
	binary, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("redis-server required for cache integration test")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	cmd := exec.Command(binary, "--bind", "127.0.0.1", "--port", fmt.Sprint(port), "--save", "", "--appendonly", "no", "--dir", filepath.Clean(t.TempDir()))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	ctx := context.Background()
	var client *xredis.Client
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		client, err = xredis.NewClient(ctx, &conf.Redis{Single: true, Address: []string{fmt.Sprintf("127.0.0.1:%d", port)}, Prefix: "test:"})
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return NewSocialQueryCache(client).(*socialQueryCache), ctx
}
func TestSocialSingleflightAndIndependentResults(t *testing.T) {
	c, ctx := testSocialCache(t)
	var loads atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			<-start
			var result map[string]int
			err := c.Read(ctx, "friend", "same-key", &result, func(context.Context) (any, error) {
				loads.Add(1)
				time.Sleep(30 * time.Millisecond)
				return map[string]int{"value": 7}, nil
			})
			if err != nil || result["value"] != 7 {
				t.Errorf("read=%v err=%v", result, err)
			}
			result["value"] = 99
		})
	}
	close(start)
	wg.Wait()
	if loads.Load() != 1 {
		t.Fatalf("loads=%d", loads.Load())
	}
	var result map[string]int
	if err := c.Read(ctx, "friend", "same-key", &result, func(context.Context) (any, error) { t.Fatal("unexpected cache miss"); return nil, nil }); err != nil || result["value"] != 7 {
		t.Fatalf("shared or uncached result: %v %v", result, err)
	}
}
func TestSocialFenceDelayedDeleteAndRestartRecovery(t *testing.T) {
	c, ctx := testSocialCache(t)
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		var result map[string]int
		done <- c.Read(ctx, "group", "slow", &result, func(context.Context) (any, error) { close(entered); <-release; return map[string]int{"value": 1}, nil })
	}()
	<-entered
	ticket, err := c.Invalidate(ctx, "group")
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var result map[string]int
	var loads int
	if err := c.Read(ctx, "group", "slow", &result, func(context.Context) (any, error) { loads++; return map[string]int{"value": 2}, nil }); err != nil {
		t.Fatal(err)
	}
	if loads != 1 || result["value"] != 2 {
		t.Fatal("old load repopulated after invalidation")
	}
	if err := c.ScheduleDelete(ctx, "group", ticket); err != nil {
		t.Fatal(err)
	}
	// Make the first delayed deletion fail; the durable ticket must remain pending.
	if err := c.client.Raw().Do(ctx, "ACL", "SETUSER", "default", "-eval", "-evalsha").Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.client.Raw().Do(ctx, "ACL", "SETUSER", "default", "+eval", "+evalsha").Err() })
	// A new cache object/worker must drain the persisted job, even without any writes in this process.
	recovered := NewSocialQueryCache(c.client)
	runCtx, cancel := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); recovered.RunDeletes(runCtx) }()
	defer func() { cancel(); <-workerDone }()
	time.Sleep(1400 * time.Millisecond)
	if n := c.client.Raw().ZCard(ctx, c.keys("group")[2]).Val(); n != 1 {
		t.Fatal("failed deletion acknowledged its ticket")
	}
	if err := c.client.Raw().Do(ctx, "ACL", "SETUSER", "default", "+eval", "+evalsha").Err(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		n, err := c.client.Raw().ZCard(ctx, c.keys("group")[2]).Result()
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if n := c.client.Raw().ZCard(ctx, c.keys("group")[2]).Val(); n != 0 {
		t.Fatal("persisted delayed delete not drained")
	}
	if n := c.client.Raw().Exists(ctx, c.keys("group")[0]).Val(); n != 0 {
		t.Fatal("second delete left cached query")
	}
}

func TestSenderInvalidationIsPerUIDAndSurvivesRestart(t *testing.T) {
	c, ctx := testSocialCache(t)
	now := int64(1000)
	c.nowMillis = func() int64 { return now }
	loads := map[string]int{}
	read := func(uid string) int {
		var value int
		err := c.Read(ctx, SenderDisplayScope, uid, &value, func(context.Context) (any, error) { loads[uid]++; return loads[uid], nil })
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	if read("10") != 1 || read("20") != 1 {
		t.Fatal("initial load")
	}
	ticket, err := c.InvalidateField(ctx, SenderDisplayScope, "10")
	if err != nil {
		t.Fatal(err)
	}
	if read("10") != 2 || read("20") != 1 {
		t.Fatal("pre-delete invalidated wrong sender")
	}
	if err := c.ScheduleDelete(ctx, SenderDisplayScope, ticket); err != nil {
		t.Fatal(err)
	}
	now += socialDeleteDelay.Milliseconds()
	recovered := NewSocialQueryCache(c.client).(*socialQueryCache)
	count, err := finishSocialDelete.Run(ctx, c.client.Raw(), recovered.keys(SenderDisplayScope), now, socialDeleteBatchSize).Int()
	if err != nil || count != 1 || read("10") != 3 || read("20") != 1 {
		t.Fatalf("delayed delete: %d %v %v", count, err, loads)
	}
}
