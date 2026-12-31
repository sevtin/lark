package seqb

import (
	"context"
	"testing"

	"github.com/redis/go-redis/v9"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestRedisDependencyValidation(t *testing.T) {
	standalone := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	defer standalone.Close()
	cluster := redis.NewClusterClient(&redis.ClusterOptions{Addrs: []string{"127.0.0.1:1"}, MaxRetries: -1, MaxRedirects: -1})
	defer cluster.Close()
	for _, client := range []redis.UniversalClient{standalone, cluster} {
		if err := validateRedis(client); err != nil {
			t.Fatal(err)
		}
	}
	unsafe := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})
	defer unsafe.Close()
	unsafeCluster := redis.NewClusterClient(&redis.ClusterOptions{Addrs: []string{"127.0.0.1:1"}})
	defer unsafeCluster.Close()
	var nilClient *redis.Client
	for _, client := range []redis.UniversalClient{nil, nilClient, unsafe, unsafeCluster} {
		if err := validateRedis(client); err == nil {
			t.Fatal("unsafe/nil Redis dependency accepted")
		}
	}
}

func TestNativeGormMySQLDriver(t *testing.T) {
	cfg := testConfig(t, ModeFast)
	db, err := gorm.Open(mysql.Open(testMySQLURL()), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	rdb := testRedisFor(t)
	ctx := context.Background()
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	a, err := New(ctx, db, rdb, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	r, err := a.Allocate(ctx, testID("mysql"), 3)
	if err != nil || r != (Range{1, 3}) {
		t.Fatalf("native mysql allocation: %+v %v", r, err)
	}
}

func TestBorrowedDependenciesRemainOpen(t *testing.T) {
	a := testAllocator(t, testConfig(t, ModeFast))
	ctx := context.Background()
	mismatched := a.cfg
	mismatched.BlockSize++
	if other, err := New(ctx, a.store.db, a.rdb, mismatched); err == nil {
		other.Close()
		t.Fatal("mismatch accepted")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if err := a.rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("borrowed Redis closed: %v", err)
	}
	pool, err := a.store.db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.PingContext(ctx); err != nil {
		t.Fatalf("borrowed MySQL closed: %v", err)
	}
	if _, err := a.Allocate(ctx, testID("closed"), 1); err == nil {
		t.Fatal("closed allocator accepted request")
	}
}

func TestInjectedTransactionIsRejected(t *testing.T) {
	cfg := testConfig(t, ModeStrict)
	a := testAllocator(t, cfg)
	tx := a.store.db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	if other, err := New(context.Background(), tx, nil, cfg); err == nil {
		other.Close()
		t.Fatal("uncommitted transaction accepted")
	}
	if err := Migrate(context.Background(), tx); err == nil {
		t.Fatal("migration accepted an outer transaction")
	}
}

func TestMySQLSettingsRemainUnchanged(t *testing.T) {
	a := testAllocator(t, testConfig(t, ModeStrict))
	pool, err := a.store.db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	var before, after string
	if err := a.store.db.Raw("SELECT @@SESSION.innodb_lock_wait_timeout").Row().Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Allocate(context.Background(), testID("settings"), 1); err != nil {
		t.Fatal(err)
	}
	if err := a.store.db.Raw("SELECT @@SESSION.innodb_lock_wait_timeout").Row().Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatalf("settings changed: %s -> %s", before, after)
	}
}
