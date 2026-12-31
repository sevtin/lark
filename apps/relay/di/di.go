package di

import (
	"go.uber.org/fx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"lark/apps/group/client"
	"lark/apps/relay/internal/config"
	"lark/apps/relay/internal/service"
	"lark/pkg/common/xdi"
	"lark/pkg/common/xkfk"
	"lark/pkg/common/xrpc"
)

func NewApp(cfg *config.Config, options ...fx.Option) *fx.App {
	base := []fx.Option{
		fx.Supply(cfg),
		xdi.KafkaConsumerGroup(),
		xdi.KafkaProducer(cfg.Producer),
		xdi.Registry(cfg.Etcd, cfg.Namespace),
		xdi.RPCClient(cfg.GRPC.Group.ServiceName, client.NewGroupClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Group.Timeout)),
		),
		fx.Provide(
			service.NewMembers,
			func(producer *xkfk.Producer) service.Publisher { return producer },
			service.NewRelay,
			func(producer *xkfk.Producer) *service.EventRelay {
				return service.NewEventRelay(producer)
			},
		),
		fx.Invoke(service.RegisterLifecycle),
	}
	return fx.New(append(base, options...)...)
}
