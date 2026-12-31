package di

import (
	"context"

	"go.uber.org/fx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	friend_client "lark/apps/friend/client"
	group_client "lark/apps/group/client"
	"lark/apps/msg/internal/config"
	"lark/apps/msg/internal/server"
	"lark/apps/msg/internal/service"
	user_client "lark/apps/user/client"
	"lark/domain/cache"
	"lark/domain/repo"
	"lark/pkg/common/xdi"
	"lark/pkg/common/xkfk"
	"lark/pkg/common/xrpc"
	"lark/pkg/common/xsnowflake"
)

func NewApp(cfg *config.Config, options ...fx.Option) *fx.App {
	base := []fx.Option{
		fx.Supply(cfg),
		xdi.Mysql(cfg.Mysql),
		xdi.Redis(cfg.Redis),
		xdi.KafkaProducer(cfg.Producer),
		xdi.KafkaConsumerGroup(),
		xdi.Registry(cfg.Etcd, cfg.Namespace),
		xdi.RPCClient(cfg.GRPC.User.ServiceName, user_client.NewUserClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.User.Timeout)),
		),
		xdi.RPCClient(cfg.GRPC.Friend.ServiceName, friend_client.NewFriendClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Friend.Timeout)),
		),
		xdi.RPCClient(cfg.GRPC.Group.ServiceName, group_client.NewGroupClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Group.Timeout)),
		),
		fx.Provide(
			repo.NewMessageRepository,
			repo.NewServiceStateRepository,
			repo.NewMessageCommitHeadRepository,
			repo.NewMessageRequestReceiptRepository,
			repo.NewMessageUserRuleRepository,
			repo.NewMessageUserDeleteRepository,
			cache.NewMessageCache,
			func(producer *xkfk.Producer) service.Publisher { return producer },
			func(producer *xkfk.Producer) service.BatchPublisher { return producer },
			service.NewMsgService,
			server.NewServer,
		),
		fx.Invoke(func(lifecycle fx.Lifecycle, bodies cache.MessageCache) {
			lifecycle.Append(fx.Hook{OnStop: func(context.Context) error {
				bodies.Close()
				return nil
			}})
		}),
		fx.Invoke(func(cfg *config.Config) error { return xsnowflake.NewSnowflake(cfg.Node) }),
		fx.Invoke(server.RegisterLifecycle, service.RegisterBatchLifecycle),
	}
	return fx.New(append(base, options...)...)
}
