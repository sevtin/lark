package xredis

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-redsync/redsync/v4"
	"github.com/go-redsync/redsync/v4/redis/goredis/v9"
	"github.com/redis/go-redis/v9"

	"lark/pkg/conf"
)

// NewClient creates an independent client. The caller owns its connection pool.
func NewClient(ctx context.Context, cfg *conf.Redis) (*Client, error) {
	if cfg == nil || len(cfg.Address) == 0 {
		return nil, errors.New("redis address is required")
	}
	for _, addr := range cfg.Address {
		if strings.TrimSpace(addr) == "" {
			return nil, errors.New("redis address is empty")
		}
	}
	if cfg.Db < 0 {
		return nil, errors.New("redis database must not be negative")
	}
	if !cfg.Single && cfg.Db != 0 {
		return nil, errors.New("redis cluster only supports database 0")
	}
	var raw redis.UniversalClient
	if cfg.Single {
		raw = redis.NewClient(&redis.Options{
			Addr:                  cfg.Address[0],
			Username:              cfg.Username,
			Password:              cfg.Password,
			DB:                    cfg.Db,
			DialTimeout:           cfg.DialTimeout,
			ReadTimeout:           cfg.ReadTimeout,
			WriteTimeout:          cfg.WriteTimeout,
			ContextTimeoutEnabled: true,
		})
	} else {
		raw = redis.NewClusterClient(&redis.ClusterOptions{
			Addrs:                 append([]string(nil), cfg.Address...),
			Username:              cfg.Username,
			Password:              cfg.Password,
			ContextTimeoutEnabled: true,
			DialTimeout:           cfg.DialTimeout,
			ReadTimeout:           cfg.ReadTimeout,
			WriteTimeout:          cfg.WriteTimeout,
		})
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := raw.Ping(pingCtx).Err(); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("connect redis: %w", err)
	}
	return WrapClient(raw, cfg.Prefix), nil
}

// WrapClient wraps an existing Redis client without opening a connection or pinging it.
// Closing the returned Client closes raw.
func WrapClient(raw redis.UniversalClient, prefix string) *Client {
	return &Client{client: raw, redsSync: redsync.New(goredis.NewPool(raw)), prefix: prefix}
}
