package seqb

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// Integration tests use a unique namespace and never FLUSHDB or touch app keys.
func testConfig(t *testing.T, mode string) Config {
	t.Helper()
	if os.Getenv("SEQ_INTEGRATION") != "1" {
		t.Skip("set SEQ_INTEGRATION=1 to test real MySQL and Redis")
	}
	cfg := DefaultConfig()
	cfg.Namespace = fmt.Sprintf("test-%d-%s", time.Now().UnixNano(), mode)
	cfg.Mode, cfg.BlockSize, cfg.PrefetchThreshold = mode, 64, 16
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		db, err := sql.Open("mysql", testMySQLURL())
		if err != nil {
			t.Error(err)
			return
		}
		defer db.Close()
		rows, err := db.QueryContext(ctx, `SELECT conv_id FROM seq_counters WHERE namespace=?`, cfg.Namespace)
		if err != nil {
			t.Error(err)
			return
		}
		rdb := testRedis()
		defer rdb.Close()
		var keys []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Error(err)
				break
			}
			key, lock := (&Allocator{cfg: cfg}).keys(testID(id))
			keys = append(keys, key, lock)
		}
		if err := rows.Err(); err != nil {
			t.Error(err)
		}
		rows.Close()
		for _, key := range keys {
			if err := rdb.Del(ctx, key).Err(); err != nil {
				t.Error(err)
			}
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM seq_counters WHERE namespace=?`, cfg.Namespace); err != nil {
			t.Error(err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM seq_namespaces WHERE namespace=?`, cfg.Namespace); err != nil {
			t.Error(err)
		}
	})
	return cfg
}

func testAllocator(t *testing.T, cfg Config) *Allocator {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := sql.Open("mysql", testMySQLURL())
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(32)
	pool.SetMaxIdleConns(8)
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{})
	if err != nil {
		pool.Close()
		t.Fatal(err)
	}
	rdb := testRedis()
	t.Cleanup(func() { rdb.Close(); pool.Close() })
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	a, err := New(ctx, db, rdb, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := a.Close(); err != nil {
			t.Error(err)
		}
	})
	return a
}

func testMySQLURL() string {
	if value := os.Getenv("SEQ_MYSQL_DSN"); value != "" {
		return value
	}
	return "root:lark@tcp(127.0.0.1:33307)/seq_demo?charset=utf8mb4"
}

func testRedis() redis.UniversalClient {
	if value := os.Getenv("SEQ_CLUSTER_ADDRS"); value != "" {
		return redis.NewClusterClient(&redis.ClusterOptions{Addrs: strings.Split(value, ","), MaxRetries: -1, MaxRedirects: -1, ContextTimeoutEnabled: true})
	}
	addr := os.Getenv("SEQ_REDIS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:6379"
	}
	return redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1, ContextTimeoutEnabled: true})
}

func closeMySQL(t *testing.T, db *gorm.DB) {
	t.Helper()
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestConfigValidation(t *testing.T) {
	cfg := DefaultConfig()
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	cfg.PrefetchThreshold = cfg.BlockSize
	if err := cfg.validate(); err == nil {
		t.Fatal("invalid threshold accepted")
	}
}

func TestRefillReservesOnlyWhenNeeded(t *testing.T) {
	a := testAllocator(t, testConfig(t, ModeFast))
	ctx := context.Background()
	tests := []struct {
		name     string
		consumed int64
		count    int64
		force    bool
		standby  bool
		wantHigh int64
	}{
		{
			name:     "full current segment",
			count:    64,
			wantHigh: 64,
		},
		{
			name:     "above threshold",
			consumed: 1,
			wantHigh: 64,
		},
		{
			name:     "at threshold",
			consumed: 48,
			wantHigh: 128,
		},
		{
			name:     "crossing batch",
			consumed: 1,
			count:    64,
			wantHigh: 128,
		},
		{
			name:     "forced warm",
			force:    true,
			wantHigh: 128,
		},
		{
			name:     "existing standby",
			force:    true,
			standby:  true,
			wantHigh: 128,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key, lock := a.keys(testID(tt.name))
			keys := []string{key, lock}
			if _, err := a.refill(ctx, testID(tt.name), keys, 0, false); err != nil {
				t.Fatal(err)
			}
			// 直接消费脚本，避免后台预加载干扰补段次数的断言。
			_, err := takeScript.Run(
				ctx,
				a.rdb,
				[]string{key, lock},
				tt.consumed,
				a.cfg.PrefetchThreshold,
			).Result()
			if err != nil {
				t.Fatal(err)
			}
			if tt.standby {
				if err := a.Warm(ctx, testID(tt.name)); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := a.refill(ctx, testID(tt.name), keys, tt.count, tt.force); err != nil {
				t.Fatal(err)
			}
			high, err := a.store.watermark(ctx, testID(tt.name))
			if err != nil || high != tt.wantHigh {
				t.Fatalf("reserved upper bound = %d, want %d: %v", high, tt.wantHigh, err)
			}
		})
	}
}

func TestConcurrentInstances(t *testing.T) {
	for _, mode := range []string{"fast", "strict"} {
		t.Run(mode, func(t *testing.T) {
			cfg := testConfig(t, mode)
			instances := make([]*Allocator, 4)
			for i := range instances {
				instances[i] = testAllocator(t, cfg)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			const workers, iterations = 32, 100
			results := make(chan Range, workers*iterations)
			errorsCh := make(chan error, workers)
			var wg sync.WaitGroup
			for worker := 0; worker < workers; worker++ {
				wg.Add(1)
				go func(worker int) {
					defer wg.Done()
					for i := 0; i < iterations; i++ {
						n := int64(i%7 + 1)
						r, err := instances[worker%4].Allocate(ctx, testID("shared"), n)
						if err != nil {
							errorsCh <- err
							return
						}
						if r.End-r.Start+1 != n {
							errorsCh <- errors.New("incorrect batch size")
							return
						}
						results <- r
					}
				}(worker)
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
			if len(ranges) != workers*iterations {
				t.Fatal("missing results")
			}
			sort.Slice(ranges, func(i, j int) bool { return ranges[i].Start < ranges[j].Start })
			want := int64(1)
			for _, r := range ranges {
				if r.Start != want {
					t.Fatalf("gap or duplicate: want %d, got %+v", want, r)
				}
				want = r.End + 1
			}
		})
	}
}

func TestCrossingBatchAndConversationIsolation(t *testing.T) {
	a := testAllocator(t, testConfig(t, "fast"))
	ctx := context.Background()
	if err := a.Warm(ctx, testID("a")); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []Range{{1, 60}, {61, 70}, {71, 128}, {129, 129}} {
		r, err := a.Allocate(ctx, testID("a"), expected.End-expected.Start+1)
		if err != nil || r != expected {
			t.Fatalf("got %+v %v, want %+v", r, err, expected)
		}
	}
	r, err := a.Allocate(ctx, testID("b"), 1)
	if err != nil || r.Start != 1 {
		t.Fatalf("conversation isolation: %+v %v", r, err)
	}
}

func TestCacheLossSkipsReservedBlocks(t *testing.T) {
	a := testAllocator(t, testConfig(t, "fast"))
	ctx := context.Background()
	if err := a.Warm(ctx, testID("lost")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Allocate(ctx, testID("lost"), 1); err != nil {
		t.Fatal(err)
	}
	high, err := a.store.watermark(ctx, testID("lost"))
	if err != nil {
		t.Fatal(err)
	}
	key, _ := a.keys(testID("lost"))
	if err := a.rdb.Del(ctx, key).Err(); err != nil {
		t.Fatal(err)
	}
	s, err := a.Status(ctx, testID("lost"))
	if err != nil || s.CursorKnown || s.Cursor != high {
		t.Fatalf("unknown cursor: %+v %v", s, err)
	}
	r, err := a.Allocate(ctx, testID("lost"), 1)
	if err != nil || r.Start <= high {
		t.Fatalf("reused reserved block: %+v high=%d %v", r, high, err)
	}
}

func TestLatePublisherAndUnlock(t *testing.T) {
	a := testAllocator(t, testConfig(t, "fast"))
	ctx := context.Background()
	key, lock := a.keys(testID("stale"))
	serverID := testServerID(t, a, "stale")
	owner := "new-owner:" + serverID
	if _, err := a.store.reserve(ctx, testID("stale"), 64); err != nil {
		t.Fatal(err)
	}
	if err := a.rdb.Set(ctx, lock, owner, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	defer a.rdb.Del(ctx, lock)
	installed, err := installScript.Run(ctx, a.rdb, []string{key, lock}, "old-owner", "", 1, 64, serverID).Int64()
	if err != nil || installed != 0 {
		t.Fatalf("stale owner published: %d %v", installed, err)
	}
	if err := unlockScript.Run(ctx, a.rdb, []string{lock}, "old-owner").Err(); err != nil {
		t.Fatal(err)
	}
	if token, err := a.rdb.Get(ctx, lock).Result(); err != nil || token != owner {
		t.Fatal("successor lock deleted")
	}
	// Even the lock owner cannot overwrite an independently recreated state.
	if err := a.rdb.HSet(ctx, key, "epoch", "new-epoch", "server_id", serverID, "curr", 128, "last", 192).Err(); err != nil {
		t.Fatal(err)
	}
	installed, err = installScript.Run(ctx, a.rdb, []string{key, lock}, owner, "old-epoch", 65, 128, serverID).Int64()
	if err != nil || installed != 0 {
		t.Fatal("stale epoch published")
	}
}

func TestBurnedRefillAndScriptReload(t *testing.T) {
	a := testAllocator(t, testConfig(t, "fast"))
	ctx := context.Background()
	// Simulate a committed reservation followed by a crash before publication.
	if _, err := a.store.reserve(ctx, testID("burned"), 64); err != nil {
		t.Fatal(err)
	}
	r, err := a.Allocate(ctx, testID("burned"), 1)
	if err != nil || r.Start != 65 {
		t.Fatalf("burned reservation reused: %+v %v", r, err)
	}
	// EVALSHA -> NOSCRIPT -> EVAL is the only safe automatic fallback.
	if err := a.rdb.ScriptLoad(ctx, takeLua).Err(); err != nil {
		t.Fatal(err)
	}
	// Use a new script hash rather than flushing scripts used by other projects.
	key, lock := a.keys(testID("burned"))
	if _, err := redis.NewScript(takeLua+"\n-- test NOSCRIPT fallback").Run(ctx, a.rdb, []string{key, lock}, 1, 16).Result(); err != nil {
		t.Fatal(err)
	}
}

func testServerID(t *testing.T, a *Allocator, id string) string {
	t.Helper()
	key, _ := a.keys(testID(id))
	info, err := a.rdb.Eval(context.Background(), "return redis.call('INFO', 'server')", []string{key}).Text()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(info, "\n") {
		if strings.HasPrefix(line, "run_id:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "run_id:"))
		}
	}
	t.Fatal("missing Redis run_id")
	return ""
}

func TestLegacyStateIsDiscarded(t *testing.T) {
	a := testAllocator(t, testConfig(t, "fast"))
	ctx := context.Background()
	if err := a.Warm(ctx, testID("legacy")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Allocate(ctx, testID("legacy"), 3); err != nil {
		t.Fatal(err)
	}
	high, err := a.store.watermark(ctx, testID("legacy"))
	if err != nil {
		t.Fatal(err)
	}
	key, _ := a.keys(testID("legacy"))
	if err := a.rdb.HDel(ctx, key, "server_id").Err(); err != nil {
		t.Fatal(err)
	}
	r, err := a.Allocate(ctx, testID("legacy"), 1)
	if err != nil || r.Start <= high {
		t.Fatalf("legacy range reused: %+v %v", r, err)
	}
}

func TestPreRestartPublisherCannotReusePersistedLock(t *testing.T) {
	a := testAllocator(t, testConfig(t, "fast"))
	ctx := context.Background()
	key, lock := a.keys(testID("old-publisher"))
	if _, err := a.store.reserve(ctx, testID("old-publisher"), 64); err != nil {
		t.Fatal(err)
	}
	oldID := strings.Repeat("0", 40)
	oldToken := "paused-owner:" + oldID
	if err := a.rdb.Set(ctx, lock, oldToken, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	installed, err := installScript.Run(ctx, a.rdb, []string{key, lock}, oldToken, "", 1, 64, oldID).Int64()
	if err != nil || installed != 0 {
		t.Fatalf("pre-restart publisher accepted: %d %v", installed, err)
	}
	// A restored old lock must not make new requests wait for its lease.
	r, err := a.Allocate(ctx, testID("old-publisher"), 1)
	if err != nil || r.Start != 65 {
		t.Fatalf("restored lock blocks recovery: %+v %v", r, err)
	}
}

func TestStaleStateWithPGUnavailableFailsClosed(t *testing.T) {
	a := testAllocator(t, testConfig(t, "fast"))
	ctx := context.Background()
	if err := a.Warm(ctx, testID("stale-pg-down")); err != nil {
		t.Fatal(err)
	}
	key, _ := a.keys(testID("stale-pg-down"))
	if err := a.rdb.HSet(ctx, key, "server_id", strings.Repeat("0", 40)).Err(); err != nil {
		t.Fatal(err)
	}
	closeMySQL(t, a.store.db)
	if _, err := a.Allocate(ctx, testID("stale-pg-down"), 1); err == nil {
		t.Fatal("old block consumed while MySQL was unavailable")
	}
	if exists, err := a.rdb.Exists(ctx, key).Result(); err != nil || exists != 0 {
		t.Fatal("stale state retained")
	}
}

func TestIntegerBoundary(t *testing.T) {
	cfg := testConfig(t, "fast")
	cfg.BlockSize, cfg.PrefetchThreshold = 8, 0
	a := testAllocator(t, cfg)
	ctx := context.Background()
	if err := a.store.db.WithContext(ctx).Exec(`INSERT INTO seq_counters(namespace,conv_id,high_watermark) VALUES(?,?,?)`, cfg.Namespace, testID("boundary"), MaxSeq-8).Error; err != nil {
		t.Fatal(err)
	}
	r, err := a.Allocate(ctx, testID("boundary"), 8)
	if err != nil || r != (Range{MaxSeq - 7, MaxSeq}) {
		t.Fatalf("integer precision: %+v %v", r, err)
	}
	if _, err := a.Allocate(ctx, testID("boundary"), 1); !errors.Is(err, ErrExhausted) {
		t.Fatalf("want exhaustion, got %v", err)
	}
}

func TestNonAdjacentSegmentNeverReusesBurnedNumbers(t *testing.T) {
	cfg := testConfig(t, "fast")
	cfg.PrefetchThreshold = 0
	a := testAllocator(t, cfg)
	ctx := context.Background()
	if _, err := a.Allocate(ctx, testID("gap"), 50); err != nil {
		t.Fatal(err)
	}
	// Lose a committed refill (65..128) before it reaches Redis.
	if _, err := a.store.reserve(ctx, testID("gap"), 64); err != nil {
		t.Fatal(err)
	}
	if err := a.Warm(ctx, testID("gap")); err != nil {
		t.Fatal(err)
	}
	r, err := a.Allocate(ctx, testID("gap"), 20)
	if err != nil || r != (Range{129, 148}) {
		t.Fatalf("unsafe gap crossing: %+v %v", r, err)
	}
}

func TestStrictWithoutRedisAndModeMismatch(t *testing.T) {
	cfg := testConfig(t, "strict")
	a := testAllocator(t, cfg)
	strict, err := New(context.Background(), a.store.db, nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer strict.Close()
	r, err := strict.Allocate(context.Background(), testID("strict"), 3)
	if err != nil || r != (Range{1, 3}) {
		t.Fatalf("strict needs redis: %+v %v", r, err)
	}
	cfg.Mode = "fast"
	if other, err := New(context.Background(), a.store.db, testRedisFor(t), cfg); err == nil {
		other.Close()
		t.Fatal("mixed namespace modes accepted")
	}
}

func TestPGUnavailableDrainsExistingSegments(t *testing.T) {
	a := testAllocator(t, testConfig(t, "fast"))
	ctx := context.Background()
	if err := a.Warm(ctx, testID("drain")); err != nil {
		t.Fatal(err)
	}
	closeMySQL(t, a.store.db)
	for _, want := range []Range{{1, 64}, {65, 128}} {
		r, err := a.Allocate(ctx, testID("drain"), 64)
		if err != nil || r != want {
			t.Fatalf("buffer unavailable: %+v %v", r, err)
		}
	}
	if _, err := a.Allocate(ctx, testID("drain"), 1); err == nil {
		t.Fatal("allocation succeeded after buffers exhausted")
	}
}

func TestRedisUnavailableDoesNotFallBackToPG(t *testing.T) {
	a := testAllocator(t, testConfig(t, "fast"))
	ctx := context.Background()
	if err := a.Warm(ctx, testID("redis-down")); err != nil {
		t.Fatal(err)
	}
	before, err := a.store.watermark(ctx, testID("redis-down"))
	if err != nil {
		t.Fatal(err)
	}
	original := a.rdb
	defer original.Close()
	a.rdb = redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	defer a.rdb.Close()
	if _, err := a.Allocate(ctx, testID("redis-down"), 1); err == nil {
		t.Fatal("Redis outage ignored")
	}
	after, err := a.store.watermark(ctx, testID("redis-down"))
	if err != nil || after != before {
		t.Fatal("unsafe MySQL fallback during Redis outage")
	}
}

func TestMallocCompatibilityAndConfigMismatch(t *testing.T) {
	cfg := testConfig(t, "fast")
	a := testAllocator(t, cfg)
	ctx := context.Background()
	base, err := a.Malloc(ctx, testID("malloc"), 3)
	if err != nil || base != 0 {
		t.Fatalf("first base %d %v", base, err)
	}
	base, err = a.Malloc(ctx, testID("malloc"), 2)
	if err != nil || base != 3 {
		t.Fatalf("second base %d %v", base, err)
	}
	base, err = a.Malloc(ctx, testID("malloc"), 0)
	if err != nil || base != 5 {
		t.Fatalf("cursor %d %v", base, err)
	}
	if _, err := a.Malloc(ctx, testID("malloc"), -1); err == nil {
		t.Fatal("negative count accepted")
	}
	cfg.BlockSize++
	if other, err := New(ctx, a.store.db, a.rdb, cfg); err == nil {
		other.Close()
		t.Fatal("mixed block sizes accepted")
	}
}

func testRedisFor(t *testing.T) redis.UniversalClient {
	rdb := testRedis()
	t.Cleanup(func() { rdb.Close() })
	return rdb
}

func testID(label string) string {
	if _, err := strconv.ParseUint(label, 10, 64); err == nil {
		return label
	}
	digest := sha256.Sum256([]byte(label))
	return strconv.FormatUint(binary.BigEndian.Uint64(digest[:8]), 10)
}
