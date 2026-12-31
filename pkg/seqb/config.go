package seqb

import (
	"errors"
	"time"
)

// Modes select shared Redis segments or durable MySQL allocation.
const (
	ModeFast   = "fast"
	ModeStrict = "strict"
)

// Config 配置连接和发号策略；同一命名空间的模式和号段大小必须一致。
type Config struct {
	MySQL             MySQLConfig
	Redis             RedisConfig
	Namespace         string // 计数隔离域；变更后使用新的独立序列。
	Mode              string // fast 共享 Redis 号段；strict 每次独立提交 MySQL。
	BlockSize         int64  // 号段大小及单次批量上限，各实例必须一致。
	PrefetchThreshold int64  // 剩余号段达到此阈值时预加载。
	Workers           int    // 有界后台补段协程数量。
}

// DefaultConfig 返回默认发号策略和连接池设置；MySQL DSN 由调用方提供。
func DefaultConfig() Config {
	return Config{
		Namespace:         "demo",
		Mode:              ModeFast,
		BlockSize:         10000,
		PrefetchThreshold: 2000,
		Workers:           4,
		MySQL: MySQLConfig{
			MaxOpenConns:    32,
			MaxIdleConns:    8,
			ConnMaxLifetime: 10 * time.Minute,
		},
		Redis: RedisConfig{
			Mode:     RedisStandalone,
			Addrs:    []string{"127.0.0.1:6379"},
			PoolSize: DefaultRedisPoolSize,
		},
	}
}

func (c Config) validate() error {
	if c.Mode != ModeFast && c.Mode != ModeStrict {
		return errors.New("mode must be fast or strict")
	}
	if len(c.Namespace) == 0 || len(c.Namespace) > 128 {
		return errors.New("namespace length must be 1..128 bytes")
	}
	if c.BlockSize < 1 || c.BlockSize > MaxSeq || c.PrefetchThreshold < 0 || c.PrefetchThreshold >= c.BlockSize {
		return errors.New("require 0 <= prefetch threshold < block size <= MaxSeq")
	}
	if c.Workers < 1 || c.Workers > 128 {
		return errors.New("workers must be 1..128")
	}
	return nil
}

// MySQLConfig 配置独立发号连接池，DSN 必须指向已按 schema.sql 建表的主库。
type MySQLConfig struct {
	DSN             string
	MaxOpenConns    int           // 零值使用默认上限 32。
	MaxIdleConns    int           // 零值不保留空闲连接。
	ConnMaxLifetime time.Duration // 连接最大存活时间；零值不限制。
	ConnMaxIdleTime time.Duration // 空闲连接最大存活时间；零值不限制。
}

// RedisStandalone 和 RedisCluster 指定部署模式，单入口集群也须显式选择 RedisCluster。
const (
	RedisStandalone      = "standalone"
	RedisCluster         = "cluster"
	DefaultRedisPoolSize = 100
)

// RedisConfig 配置共享发号缓存，重试和主节点路由由包内控制。
type RedisConfig struct {
	Mode         string // 空值等同 RedisStandalone。
	Addrs        []string
	Username     string
	Password     string
	DB           int // 仅 standalone 支持，cluster 必须为零。
	PoolSize     int // 每个节点的连接预算；零值使用 DefaultRedisPoolSize。
	MaxIdleConns int // 每个节点最大空闲连接；零值沿用 PoolSize。
}

func (c Config) validateConnections() error {
	if c.MySQL.DSN == "" {
		return errors.New("MySQL DSN is required")
	}
	if c.MySQL.MaxOpenConns < 0 || c.MySQL.MaxIdleConns < 0 || c.MySQL.ConnMaxLifetime < 0 || c.MySQL.ConnMaxIdleTime < 0 {
		return errors.New("MySQL pool settings must not be negative")
	}
	maxOpen := c.MySQL.MaxOpenConns
	if maxOpen == 0 {
		maxOpen = 32
	}
	if c.MySQL.MaxIdleConns > maxOpen {
		return errors.New("MySQL max idle connections must not exceed max open connections")
	}
	if c.Mode == ModeStrict {
		return nil
	}
	size := c.Redis.PoolSize
	if size == 0 {
		size = DefaultRedisPoolSize
	}
	if size < 0 || c.Redis.MaxIdleConns < 0 || c.Redis.MaxIdleConns > size {
		return errors.New("Redis pool requires nonnegative size and idle connections <= pool size")
	}
	switch c.Redis.Mode {
	case "", RedisStandalone:
		if len(c.Redis.Addrs) != 1 {
			return errors.New("standalone Redis requires exactly one address")
		}
	case RedisCluster:
		if len(c.Redis.Addrs) == 0 || c.Redis.DB != 0 {
			return errors.New("Redis Cluster requires addresses and DB=0")
		}
	default:
		return errors.New("Redis mode must be standalone or cluster")
	}
	if c.Redis.DB < 0 {
		return errors.New("Redis DB must not be negative")
	}
	for _, addr := range c.Redis.Addrs {
		if addr == "" {
			return errors.New("Redis address must not be empty")
		}
	}
	return nil
}
