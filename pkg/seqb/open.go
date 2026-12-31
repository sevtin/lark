package seqb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// Open 创建独立的发号器并管理连接；表必须预先按 schema.sql 手动创建。
// 初始化失败会释放已创建的连接，成功后由 Close 释放；不自动建库或建表。
func Open(ctx context.Context, cfg Config) (*Allocator, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if err := cfg.validateConnections(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pool, err := sql.Open("mysql", cfg.MySQL.DSN)
	if err != nil {
		return nil, fmt.Errorf("open mysql: %w", err)
	}
	var rdb redis.UniversalClient
	closeDeps := func() error {
		var redisErr error
		if rdb != nil {
			redisErr = rdb.Close()
		}
		return errors.Join(redisErr, pool.Close())
	}
	ready := false
	defer func() {
		if !ready {
			_ = closeDeps()
		}
	}()
	maxOpen := cfg.MySQL.MaxOpenConns
	if maxOpen == 0 {
		maxOpen = 32
	}
	pool.SetMaxOpenConns(maxOpen)
	pool.SetMaxIdleConns(cfg.MySQL.MaxIdleConns)
	pool.SetConnMaxLifetime(cfg.MySQL.ConnMaxLifetime)
	pool.SetConnMaxIdleTime(cfg.MySQL.ConnMaxIdleTime)
	if err := pool.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("ping mysql: %w", err)
	}
	var ver string
	if err := pool.QueryRowContext(ctx, "SELECT VERSION()").Scan(&ver); err != nil {
		return nil, fmt.Errorf("query mysql ver: %w", err)
	}
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool, ServerVersion: ver, SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing: true,
	})
	if err != nil {
		return nil, fmt.Errorf("initialize mysql: %w", err)
	}
	// 只检查发号所需列是否可读，不执行建表或迁移；缺少计数表时启动即失败。
	if err := db.WithContext(ctx).Exec(`SELECT namespace, conv_id, high_watermark, updated_at
  FROM seq_counters LIMIT 0`).Error; err != nil {
		return nil, fmt.Errorf("check seq schema (apply schema.sql first): %w", err)
	}
	if cfg.Mode == ModeFast {
		rdb = openRedis(cfg.Redis)
		if err := rdb.Ping(ctx).Err(); err != nil {
			return nil, fmt.Errorf("ping redis: %w", err)
		}
	}
	a, err := New(ctx, db, rdb, cfg)
	if err != nil {
		return nil, err
	}
	a.closeDeps = closeDeps
	ready = true
	return a, nil
}

func openRedis(cfg RedisConfig) redis.UniversalClient {
	size := cfg.PoolSize
	if size == 0 {
		size = DefaultRedisPoolSize
	}
	idle := cfg.MaxIdleConns
	if idle == 0 {
		idle = size
	}
	if cfg.Mode == RedisCluster {
		return redis.NewClusterClient(&redis.ClusterOptions{
			PoolSize: size, MaxIdleConns: idle, MaxActiveConns: size,
			Addrs:                 append([]string(nil), cfg.Addrs...),
			Username:              cfg.Username,
			Password:              cfg.Password,
			MaxRetries:            -1,
			MaxRedirects:          -1,
			ContextTimeoutEnabled: true,
		})
	}
	return redis.NewClient(&redis.Options{
		PoolSize: size, MaxIdleConns: idle, MaxActiveConns: size,
		Addr:                  cfg.Addrs[0],
		Username:              cfg.Username,
		Password:              cfg.Password,
		DB:                    cfg.DB,
		MaxRetries:            -1,
		ContextTimeoutEnabled: true,
	})
}
