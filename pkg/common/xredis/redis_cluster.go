package xredis

import (
	"context"

	"lark/pkg/conf"
)

// RedisCluster retains the original concrete type and shares Client behavior.
type RedisCluster struct{ *Client }

func NewRedisCluster(cfg *conf.Redis) RedisIface {
	if cfg == nil {
		panic("redis config is nil")
	}
	options := *cfg
	options.Single = false
	client, err := NewClient(context.Background(), &options)
	if err != nil {
		panic(err)
	}
	return &RedisCluster{Client: client}
}
