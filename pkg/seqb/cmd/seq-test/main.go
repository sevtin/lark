package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"seqb"

	_ "github.com/go-sql-driver/mysql"
)

const (
	// 表不记录分组，因此固定发号身份，避免不同分组从 1 开始导致假重复。
	testNamespace    = "seq-test"
	testConversation = "1"
	requestTimeout   = 10 * time.Second
)

type summary struct {
	Concurrency      int     `json:"concurrency"`
	Requests         int64   `json:"requests"`
	Allocated        int64   `json:"allocated"`
	Inserted         int64   `json:"inserted"`
	AllocationFailed int64   `json:"allocation_failed"`
	InsertFailed     int64   `json:"insert_failed"`
	Seconds          float64 `json:"seconds"`
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil {
		slog.Error("seq 并发测试失败", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("seq-test", flag.ContinueOnError)
	mysqlDSN := flags.String("mysql", env("SEQ_MYSQL_DSN", "root:lark@tcp(127.0.0.1:33307)/seq_demo?charset=utf8mb4"), "MySQL 主库连接，须已应用 schema.sql")
	redisAddr := flags.String("redis", env("SEQ_REDIS_ADDR", "127.0.0.1:6379"), "Redis 地址，多个 Cluster 地址用逗号分隔")
	concurrency := flags.Int("concurrency", 200, "并发 worker 数")
	requests := flags.Int64("requests", 20000, "取号总次数，每次获取一个 seq")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *concurrency < 1 || *requests < int64(*concurrency) {
		return errors.New("不接受位置参数，且 requests >= concurrency >= 1")
	}

	cfg := seqb.DefaultConfig()
	cfg.Namespace = testNamespace
	cfg.MySQL.DSN = *mysqlDSN
	cfg.Redis.Addrs = strings.Split(*redisAddr, ",")
	for i := range cfg.Redis.Addrs {
		cfg.Redis.Addrs[i] = strings.TrimSpace(cfg.Redis.Addrs[i])
	}
	if len(cfg.Redis.Addrs) > 1 {
		cfg.Redis.Mode = seqb.RedisCluster
	}
	a, err := seqb.Open(ctx, cfg)
	if err != nil {
		return err
	}
	defer a.Close()

	db, err := sql.Open("mysql", *mysqlDSN)
	if err != nil {
		return err
	}
	defer db.Close()
	// 写结果使用独立有界连接池，不占用发号器预留号段的连接。
	db.SetMaxOpenConns(32)
	db.SetMaxIdleConns(8)
	setupCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if _, err := db.ExecContext(setupCtx, `CREATE TABLE IF NOT EXISTS seq_test_results (
		id bigint unsigned AUTO_INCREMENT PRIMARY KEY,
		seq bigint NOT NULL
	)`); err != nil {
		return fmt.Errorf("创建结果表: %w", err)
	}
	insert, err := db.PrepareContext(setupCtx, "INSERT INTO seq_test_results(seq) VALUES (?)")
	if err != nil {
		return err
	}
	defer insert.Close()

	result, err := collect(ctx, a, insert, *requests, *concurrency)
	if writeErr := json.NewEncoder(os.Stdout).Encode(result); writeErr != nil {
		return errors.Join(err, writeErr)
	}
	return err
}

func collect(ctx context.Context, a *seqb.Allocator, insert *sql.Stmt, requests int64, concurrency int) (summary, error) {
	var index atomic.Int64
	var allocated atomic.Int64
	var inserted atomic.Int64
	var allocationFailed atomic.Int64
	var insertFailed atomic.Int64
	var firstErr error
	var errorOnce sync.Once
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for ctx.Err() == nil && index.Add(1) <= requests {
				requestCtx, cancel := context.WithTimeout(ctx, requestTimeout)
				value, err := a.Next(requestCtx, testConversation)
				if err != nil {
					allocationFailed.Add(1)
					cancel()
					errorOnce.Do(func() { firstErr = fmt.Errorf("获取 seq: %w", err) })
					continue
				}
				allocated.Add(1)
				// 不设 seq 唯一约束、不忽略冲突、不重新取号，保留重复值作为证据。
				_, err = insert.ExecContext(requestCtx, value)
				cancel()
				if err != nil {
					insertFailed.Add(1)
					errorOnce.Do(func() { firstErr = fmt.Errorf("写入 seq %d: %w", value, err) })
					continue
				}
				inserted.Add(1)
			}
		}()
	}
	started := time.Now()
	close(start)
	wg.Wait()
	return summary{
		Concurrency:      concurrency,
		Requests:         requests,
		Allocated:        allocated.Load(),
		Inserted:         inserted.Load(),
		AllocationFailed: allocationFailed.Load(),
		InsertFailed:     insertFailed.Load(),
		Seconds:          time.Since(started).Seconds(),
	}, errors.Join(firstErr, ctx.Err())
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
