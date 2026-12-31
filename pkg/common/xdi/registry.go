package xdi

import (
	"context"
	"errors"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
	"go.uber.org/fx"

	registry_etcd "lark/pkg/common/xrpc/registry/etcd"
	"lark/pkg/conf"
)

// Registry provides the xrpc registry and owns the underlying etcd client.
func Registry(cfg conf.Etcd, namespace string) fx.Option {
	return fx.Provide(func(lifecycle fx.Lifecycle) (*registry_etcd.Registry, error) {
		client, err := clientv3.New(clientv3.Config{
			Endpoints:   cfg.Endpoints,
			Username:    cfg.Username,
			Password:    cfg.Password,
			DialTimeout: 5 * time.Second,
		})
		if err != nil {
			return nil, err
		}
		discovery, err := registry_etcd.New(client, registry_etcd.WithNamespace(namespace))
		if err != nil {
			_ = client.Close()
			return nil, err
		}
		lifecycle.Append(fx.Hook{
			OnStop: func(context.Context) error {
				// Stop registry watches/leases before closing their SDK client.
				registryErr := discovery.Close()
				clientErr := client.Close()
				return errors.Join(registryErr, clientErr)
			},
		})
		return discovery, nil
	})
}
