package xdi

import (
	"context"
	"time"

	"go.uber.org/fx"

	"lark/pkg/common/xredis"
	"lark/pkg/conf"
)

// Redis provides an independent client and closes it after its dependents stop.
func Redis(cfg conf.Redis) fx.Option {
	return fx.Provide(func(lifecycle fx.Lifecycle) (*xredis.Client, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		client, err := xredis.NewClient(ctx, &cfg)
		if err != nil {
			return nil, err
		}
		lifecycle.Append(fx.Hook{
			OnStop: func(context.Context) error { return client.Close() },
		})
		return client, nil
	})
}
