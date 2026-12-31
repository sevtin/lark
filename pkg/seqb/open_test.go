package seqb

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
)

func TestConnectionConfigValidation(t *testing.T) {
	valid := DefaultConfig()
	valid.MySQL.DSN = "root@tcp(localhost:3306)/seq_test"
	for _, test := range []struct {
		name   string
		change func(*Config)
	}{
		{
			name:   "missing DSN",
			change: func(c *Config) { c.MySQL.DSN = "" },
		},
		{
			name:   "negative pool size",
			change: func(c *Config) { c.MySQL.MaxOpenConns = -1 },
		},
		{
			name:   "negative idle timeout",
			change: func(c *Config) { c.MySQL.ConnMaxIdleTime = -time.Second },
		},
		{
			name:   "idle exceeds open",
			change: func(c *Config) { c.MySQL.MaxIdleConns = 33 },
		},
		{
			name:   "negative Redis pool",
			change: func(c *Config) { c.Redis.PoolSize = -1 },
		},
		{
			name:   "oversized Redis idle pool",
			change: func(c *Config) { c.Redis.MaxIdleConns = 101 },
		},
		{
			name:   "standalone multiple addresses",
			change: func(c *Config) { c.Redis.Addrs = []string{"a", "b"} },
		},
		{
			name:   "empty address",
			change: func(c *Config) { c.Redis.Addrs = []string{""} },
		},
		{
			name:   "unknown Redis mode",
			change: func(c *Config) { c.Redis.Mode = "other" },
		},
		{
			name: "cluster database",
			change: func(c *Config) {
				c.Redis.Mode = RedisCluster
				c.Redis.DB = 1
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := valid
			test.change(&cfg)
			if _, err := Open(context.Background(), cfg); err == nil {
				t.Fatal("invalid connection config accepted")
			}
		})
	}
	if err := valid.validateConnections(); err != nil {
		t.Fatal(err)
	}
	valid.Redis.Mode = RedisCluster
	if err := valid.validateConnections(); err != nil {
		t.Fatalf("single-entry cluster rejected: %v", err)
	}
	valid.Mode = ModeStrict
	valid.Redis = RedisConfig{}
	if err := valid.validateConnections(); err != nil {
		t.Fatalf("strict requires Redis: %v", err)
	}
}

func TestOwnedRedisSafety(t *testing.T) {
	for _, mode := range []string{RedisStandalone, RedisCluster} {
		for _, maxIdle := range []int{0, 16} {
			client := openRedis(RedisConfig{
				Mode: mode, MaxIdleConns: maxIdle,
				Addrs: []string{"127.0.0.1:1"},
			})
			if err := validateRedis(client); err != nil {
				t.Fatal(err)
			}
			var size, idle, active int
			switch c := client.(type) {
			case *redis.Client:
				size, idle, active = c.Options().PoolSize, c.Options().MaxIdleConns, c.Options().MaxActiveConns
			case *redis.ClusterClient:
				size, idle, active = c.Options().PoolSize, c.Options().MaxIdleConns, c.Options().MaxActiveConns
			}
			wantIdle := maxIdle
			if wantIdle == 0 {
				wantIdle = 100
			}
			if size != 100 || idle != wantIdle || active != 100 {
				t.Fatalf("mode=%s pool=%d idle=%d active=%d", mode, size, idle, active)
			}
			if err := client.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestConcurrentCloseReleasesOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	want := errors.New("close failed")
	var calls atomic.Int64
	a := &Allocator{
		ctx:    ctx,
		cancel: cancel,
		closeDeps: func() error {
			calls.Add(1)
			return want
		},
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := a.Close(); !errors.Is(err, want) {
				t.Errorf("close error: %v", err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("dependencies closed %d times", calls.Load())
	}
}

func ownedTestConfig(cfg Config) Config {
	cfg.MySQL.DSN = testMySQLURL()
	if addrs := os.Getenv("SEQ_CLUSTER_ADDRS"); addrs != "" {
		cfg.Redis.Mode = RedisCluster
		cfg.Redis.Addrs = strings.Split(addrs, ",")
	} else if addr := os.Getenv("SEQ_REDIS_ADDR"); addr != "" {
		cfg.Redis.Addrs = []string{addr}
	}
	return cfg
}

func TestOpenNextAndOwnership(t *testing.T) {
	for _, mode := range []string{ModeFast, ModeStrict} {
		t.Run(mode, func(t *testing.T) {
			cfg := ownedTestConfig(testConfig(t, mode))
			// 测试夹具负责预建表，Open 的调用方只传配置。
			testAllocator(t, cfg)
			ctx, cancel := context.WithCancel(context.Background())
			a, err := Open(ctx, cfg)
			cancel()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = a.Close() })
			peer, err := Open(context.Background(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			for i, generator := range []*Allocator{a, peer, a} {
				id, err := generator.Next(context.Background(), testID("next"))
				if err != nil || id != int64(i+1) {
					t.Fatalf("Next: id=%d err=%v", id, err)
				}
			}
			if id, err := a.Next(context.Background(), testID("another")); err != nil || id != 1 {
				t.Fatalf("independent group: id=%d err=%v", id, err)
			}
			pool, err := a.store.db.DB()
			if err != nil {
				t.Fatal(err)
			}
			if mode == ModeStrict && a.rdb != nil {
				t.Fatal("strict mode created Redis")
			}
			if err := a.Close(); err != nil {
				t.Fatal(err)
			}
			if err := pool.PingContext(context.Background()); err == nil {
				t.Fatal("owned MySQL left open")
			}
			if a.rdb != nil && a.rdb.Ping(context.Background()).Err() == nil {
				t.Fatal("owned Redis left open")
			}
			if _, err := a.Next(context.Background(), testID("next")); !errors.Is(err, context.Canceled) {
				t.Fatalf("closed Next: %v", err)
			}
			if err := a.Close(); err != nil {
				t.Fatalf("repeated Close: %v", err)
			}
		})
	}
}

func TestOpenDoesNotCreateTables(t *testing.T) {
	cfg := ownedTestConfig(testConfig(t, ModeStrict))
	existing := testAllocator(t, cfg)
	dsn, err := mysql.ParseDSN(cfg.MySQL.DSN)
	if err != nil {
		t.Fatal(err)
	}
	name := "seq_empty_" + strings.ReplaceAll(cfg.Namespace, "-", "_")
	if err := existing.store.db.Exec("CREATE DATABASE `" + name + "`").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { existing.store.db.Exec("DROP DATABASE `" + name + "`") })
	dsn.DBName = name
	cfg.MySQL.DSN = dsn.FormatDSN()
	if a, err := Open(context.Background(), cfg); err == nil {
		a.Close()
		t.Fatal("Open accepted missing tables")
	}
	var count int64
	if err := existing.store.db.Raw(`SELECT count(*) FROM information_schema.TABLES
  WHERE TABLE_SCHEMA=? AND TABLE_NAME IN ('seq_namespaces','seq_counters')`, name).Scan(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("Open created tables")
	}
}
