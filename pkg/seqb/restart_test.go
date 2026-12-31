package seqb

import (
	"context"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// Optional real restart test. Use ONLY a disposable Redis named seq-recovery-*.
// Start it with --save "" --appendonly no, so SAVE captures the old cursor and
// subsequent allocations are not persisted before the simulated crash.
func TestRedisRestartRestoredSnapshot(t *testing.T) {
	container := os.Getenv("SEQ_RESTART_REDIS_CONTAINER")
	if container == "" {
		t.Skip("set SEQ_RESTART_REDIS_CONTAINER for an isolated Redis restart test")
	}
	if !strings.HasPrefix(container, "seq-recovery-") {
		t.Fatal("refusing to restart a non-test container")
	}
	cfg := testConfig(t, "fast")
	a := testAllocator(t, cfg)
	instances := []*Allocator{a}
	for i := 1; i < 4; i++ {
		instances = append(instances, testAllocator(t, cfg))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := a.Warm(ctx, testID("restart")); err != nil {
		t.Fatal(err)
	}
	high, err := a.store.watermark(ctx, testID("restart"))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.rdb.Save(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	first, err := a.Allocate(ctx, testID("restart"), 3)
	if err != nil || first != (Range{1, 3}) {
		t.Fatalf("initial allocation: %+v %v", first, err)
	}
	for _, args := range [][]string{{"kill", "--signal=KILL", container}, {"start", container}} {
		if output, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput(); err != nil {
			t.Fatalf("docker: %s %v", output, err)
		}
	}
	for a.rdb.Ping(ctx).Err() != nil {
		if err := pause(ctx); err != nil {
			t.Fatal(err)
		}
	}
	second, err := a.Allocate(ctx, testID("restart"), 3)
	if err != nil {
		t.Fatal(err)
	}
	if second.Start <= high {
		t.Fatalf("reissued pre-restart block: first=%+v recovered=%+v reserved=%d", first, second, high)
	}
	t.Logf("first=%+v recovered=%+v reserved_before_restart=%d", first, second, high)
	results := make(chan Range, 40)
	errorsCh := make(chan error, 4)
	var wg sync.WaitGroup
	for _, instance := range instances {
		wg.Add(1)
		go func(instance *Allocator) {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				r, err := instance.Allocate(ctx, testID("restart"), 1)
				if err != nil {
					errorsCh <- err
					return
				}
				results <- r
			}
		}(instance)
	}
	wg.Wait()
	close(results)
	close(errorsCh)
	for err := range errorsCh {
		t.Fatal(err)
	}
	var ranges []Range
	for r := range results {
		ranges = append(ranges, r)
	}
	if len(ranges) != 40 {
		t.Fatal("missing post-restart results")
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].Start < ranges[j].Start })
	for i, r := range ranges {
		if r.Start != second.End+int64(i)+1 {
			t.Fatalf("post-restart gap or duplicate: %+v", ranges)
		}
	}
}
