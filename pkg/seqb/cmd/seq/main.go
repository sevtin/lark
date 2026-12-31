package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"seqb"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func main() {
	if err := run(); err != nil {
		slog.Error("seq", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: seq init|serve|alloc|warm|status|bench [flags]")
	}
	command := os.Args[1]
	cfg := seqb.DefaultConfig()
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	mysqlDSN := flags.String("mysql", env("SEQ_MYSQL_DSN", "root:lark@tcp(127.0.0.1:33307)/seq_demo?charset=utf8mb4"), "MySQL DSN")
	redisAddr := flags.String("redis", env("SEQ_REDIS_ADDR", "127.0.0.1:6379"), "Redis address, or comma-separated Cluster addresses")
	flags.StringVar(&cfg.Namespace, "namespace", "demo", "shared namespace; mode cannot change")
	flags.StringVar(&cfg.Mode, "mode", "fast", "fast or strict")
	flags.Int64Var(&cfg.BlockSize, "block", cfg.BlockSize, "reserved segment size / max batch size")
	flags.Int64Var(&cfg.PrefetchThreshold, "threshold", cfg.PrefetchThreshold, "prefetch when remaining <= threshold")
	id := flags.String("conversation", "1", "unsigned decimal conversation ID")
	count := flags.Int64("count", 1, "batch size")
	addr := flags.String("listen", "127.0.0.1:8088", "HTTP listen address")
	clients := flags.Int("clients", 4, "independent allocator clients for benchmark")
	workers := flags.Int("concurrency", 64, "benchmark concurrency")
	requests := flags.Int("requests", 10000, "benchmark requests")
	if err := flags.Parse(os.Args[2:]); err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if command == "init" {
		if err := createDatabase(ctx, *mysqlDSN); err != nil {
			return err
		}
	}
	startCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	factory := func(ctx context.Context) (*seqb.Allocator, func(), error) {
		return openAllocator(ctx, cfg, *mysqlDSN, *redisAddr, command == "init")
	}
	a, cleanup, err := factory(startCtx)
	stop()
	if err != nil {
		return err
	}
	defer cleanup()
	switch command {
	case "init":
		return printJSON(map[string]string{"database": "ready", "namespace": cfg.Namespace, "mode": cfg.Mode})
	case "alloc":
		r, err := a.Allocate(ctx, *id, *count)
		if err != nil {
			return err
		}
		return printJSON(r)
	case "warm":
		if err := a.Warm(ctx, *id); err != nil {
			return err
		}
		return printJSON(map[string]string{"status": "ready"})
	case "status":
		s, err := a.Status(ctx, *id)
		if err != nil {
			return err
		}
		return printJSON(s)
	case "serve":
		return serve(ctx, a, *addr)
	case "bench":
		return benchmark(ctx, cfg, a, factory, *id, *count, *clients, *workers, *requests)
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
func printJSON(value any) error { return json.NewEncoder(os.Stdout).Encode(value) }

func createDatabase(ctx context.Context, rawDSN string) error {
	dsn, err := mysqldriver.ParseDSN(rawDSN)
	if err != nil {
		return err
	}
	if dsn.DBName != "seq_demo" {
		return errors.New("init only creates seq_demo; provision other databases yourself")
	}
	dsn.DBName = ""
	db, err := sql.Open("mysql", dsn.FormatDSN())
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, "CREATE DATABASE IF NOT EXISTS seq_demo CHARACTER SET utf8mb4")
	return err
}

type request struct {
	ConvID string `json:"conv_id"`
	Count  int64  `json:"count"`
}

// serve 启动 SEQ HTTP 服务，提供号段分配、预热和状态查询接口。
// POST 请求体最多 4096 字节，拒绝未知字段；JSON 解码失败返回 400，
// 分配器操作失败返回 503 和 {error}，成功返回对应的 JSON 结果。
func serve(ctx context.Context, a *seqb.Allocator, addr string) error {
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, value any, err error) {
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			value = map[string]string{"error": err.Error()}
		}
		_ = json.NewEncoder(w).Encode(value)
	}
	decode := func(w http.ResponseWriter, r *http.Request) (request, error) {
		var req request
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		err := decoder.Decode(&req)
		return req, err
	}
	// POST /allocate：为 conv_id 分配 count 个连续序列号。
	// 请求体 {conv_id,count}，count 必须在 1 到配置的 BlockSize 之间。
	// 返回 {start,end}，区间包含首尾；分配成功不代表对应消息已提交。
	mux.HandleFunc("POST /allocate", func(w http.ResponseWriter, r *http.Request) {
		req, err := decode(w, r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		result, err := a.Allocate(r.Context(), req.ConvID, req.Count)
		write(w, result, err)
	})
	// POST /warm：为 conv_id 预留当前号段和备用号段，不消费序列号。
	// 请求体 {conv_id}（count 字段不参与预热），成功返回 {status:"ready"}。
	// 仅 fast 模式支持预热，strict 模式调用会返回 503。
	mux.HandleFunc("POST /warm", func(w http.ResponseWriter, r *http.Request) {
		req, err := decode(w, r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		write(w, map[string]string{"status": "ready"}, a.Warm(r.Context(), req.ConvID))
	})
	// GET /status?conv_id=...：查询发号游标、MySQL 预留上界和运行模式。
	// 返回 {cursor,reserved_upper_bound,cursor_known,mode}；缓存缺失时
	// cursor 使用 MySQL 预留上界且 cursor_known=false，不代表消息落库进度。
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		s, err := a.Status(r.Context(), r.URL.Query().Get("conv_id"))
		write(w, s, err)
	})
	server := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	slog.Info("seq listening", "address", listener.Addr())
	return serveHTTP(ctx, server, listener)
}

func serveHTTP(ctx context.Context, server *http.Server, listener net.Listener) error {
	finished := make(chan struct{})
	defer close(finished)
	drained := make(chan error, 1)
	go func() {
		select {
		case <-ctx.Done():
		case <-finished:
			return
		}
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err := server.Shutdown(shutdown)
		if err != nil {
			err = errors.Join(err, server.Close())
		}
		drained <- err
	}()
	err := server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		if ctx.Err() == nil {
			return err
		}
		return <-drained
	}
	return err
}

func benchmark(ctx context.Context, cfg seqb.Config, first *seqb.Allocator, factory func(context.Context) (*seqb.Allocator, func(), error), id string, count int64, clients, workers, requests int) error {
	if clients < 1 || clients > 128 || workers < 1 || requests < 1 {
		return errors.New("invalid benchmark limits")
	}
	allocators := []*seqb.Allocator{first}
	for i := 1; i < clients; i++ {
		a, cleanup, err := factory(ctx)
		if err != nil {
			return err
		}
		defer cleanup()
		allocators = append(allocators, a)
	}
	if cfg.Mode == "fast" {
		if err := first.Warm(ctx, id); err != nil {
			return err
		}
	}
	type sample struct {
		value   seqb.Range
		latency time.Duration
		err     error
	}
	samples := make([]sample, requests)
	var index atomic.Int64
	var wg sync.WaitGroup
	start := time.Now()
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for {
				i := int(index.Add(1) - 1)
				if i >= requests {
					return
				}
				started := time.Now()
				value, err := allocators[worker%clients].Allocate(ctx, id, count)
				samples[i] = sample{value, time.Since(started), err}
			}
		}(worker)
	}
	wg.Wait()
	elapsed := time.Since(start)
	latencies := make([]time.Duration, requests)
	for i, s := range samples {
		if s.err != nil {
			return fmt.Errorf("request %d: %w", i, s.err)
		}
		latencies[i] = s.latency
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i].value.Start < samples[j].value.Start })
	gaps := int64(0)
	for i := 1; i < len(samples); i++ {
		previous, current := samples[i-1].value, samples[i].value
		if current.Start <= previous.End {
			return errors.New("duplicate/overlapping sequence range")
		}
		gaps += current.Start - previous.End - 1
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	return printJSON(map[string]any{"requests": requests, "clients": clients, "concurrency": workers,
		"seconds": elapsed.Seconds(), "requests_per_second": float64(requests) / elapsed.Seconds(),
		"seqs_per_second": float64(requests) * float64(count) / elapsed.Seconds(), "gaps": gaps,
		"p50": latencies[(requests-1)*50/100].String(), "p99": latencies[(requests-1)*99/100].String(),
		"first": strconv.FormatInt(samples[0].value.Start, 10), "last": strconv.FormatInt(samples[requests-1].value.End, 10)})
}

// openAllocator 演示包内连接管理；只有显式 init 命令负责建表。
func openAllocator(ctx context.Context, cfg seqb.Config, mysqlDSN, redisAddr string, migrate bool) (*seqb.Allocator, func(), error) {
	if migrate {
		if err := migrateSchema(ctx, mysqlDSN); err != nil {
			return nil, nil, err
		}
	}
	cfg.MySQL.DSN = mysqlDSN
	cfg.Redis.Addrs = strings.Split(redisAddr, ",")
	if len(cfg.Redis.Addrs) > 1 {
		cfg.Redis.Mode = seqb.RedisCluster
	}
	a, err := seqb.Open(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	return a, func() {
		if err := a.Close(); err != nil {
			slog.Warn("seq close failed", "error", err)
		}
	}, nil
}

func migrateSchema(ctx context.Context, mysqlDSN string) error {
	pool, err := sql.Open("mysql", mysqlDSN)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := pool.PingContext(ctx); err != nil {
		return err
	}
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), &gorm.Config{
		DisableAutomaticPing: true,
	})
	if err != nil {
		return err
	}
	return seqb.Migrate(ctx, db)
}
