package di

import (
	"lark/apps/internal/socialcache"
	userclient "lark/apps/user/client"
	"lark/domain/cache"
	"lark/pkg/common/xkfk"
	"lark/pkg/common/xrpc"
	"lark/pkg/common/xsnowflake"

	"go.uber.org/fx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"lark/apps/friend/internal/config"
	"lark/apps/friend/internal/server"
	"lark/apps/friend/internal/service"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/common/xdi"
	"lark/pkg/eventwire"
	"lark/pkg/relationtip"
)

func NewApp(cfg *config.Config, options ...fx.Option) *fx.App {
	base := []fx.Option{
		fx.Supply(cfg),
		xdi.Mysql(cfg.Mysql),
		xdi.KafkaProducer(cfg.Producer),
		xdi.Redis(cfg.Redis),
		xdi.RPCClient(cfg.GRPC.User.ServiceName, userclient.NewUserClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.User.Timeout))),
		xdi.Registry(cfg.Etcd, cfg.Namespace),
		fx.Provide(
			cache.NewSocialQueryCache,
			relationtip.NewSender,
			eventwire.NewSender,
			func(producer *xkfk.Producer) eventwire.Publisher { return producer },
			func(producer *xkfk.Producer) relationtip.Publisher { return producer },
			repo.NewConversationSyncPendingRepository,
			repo.NewUserListStateRepository,
			repo.NewUserConversationRepository,
			repo.NewFriendRepository,
			repo.NewUserProfileRepository,
			repo.NewUserAccountRepository,
			repo.NewUserBlockRepository,
			repo.NewFriendRequestRepository,
			query.NewPrivateAccessQuery,
			repo.NewConversationRepository,
			repo.NewConversationMemberRepository,
			service.NewFriendService,
			server.NewServer,
		),
		fx.Invoke(initialize, socialcache.RegisterDeletes, server.RegisterLifecycle),
	}
	return fx.New(append(base, options...)...)
}

func initialize(cfg *config.Config) error { return xsnowflake.NewSnowflake(cfg.Node) }
