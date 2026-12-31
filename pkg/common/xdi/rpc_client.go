package xdi

import (
	"context"

	"go.uber.org/fx"
	"google.golang.org/grpc"

	"lark/pkg/common/xrpc"
	registry_etcd "lark/pkg/common/xrpc/registry/etcd"
)

// RPCClient provides a typed client and owns its discovered connection. Each
// service's client type can be injected independently in the same Fx app.
func RPCClient[T any](
	service string,
	constructor func(*grpc.ClientConn) T,
	options ...grpc.DialOption,
) fx.Option {
	return fx.Provide(func(lifecycle fx.Lifecycle, discovery *registry_etcd.Registry) (T, error) {
		conn, err := xrpc.NewClient(service, discovery, options...)
		if err != nil {
			var zero T
			return zero, err
		}
		lifecycle.Append(fx.Hook{
			OnStart: func(context.Context) error {
				conn.Connect()
				return nil
			},
			OnStop: func(context.Context) error { return conn.Close() },
		})
		return constructor(conn), nil
	})
}
