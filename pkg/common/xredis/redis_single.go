package xredis

import (
	"context"

	"lark/pkg/conf"
)

// RedisSingle retains the original concrete type and shares Client behavior.
type RedisSingle struct{ *Client }

func NewRedisSingle(cfg *conf.Redis) RedisIface {
	if cfg == nil {
		panic("redis config is nil")
	}
	options := *cfg
	options.Single = true
	client, err := NewClient(context.Background(), &options)
	if err != nil {
		panic(err)
	}
	return &RedisSingle{Client: client}
}
