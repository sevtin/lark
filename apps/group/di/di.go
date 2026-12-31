package di

import (
	"go.uber.org/fx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"lark/apps/group/internal/config"
	"lark/apps/group/internal/server"
	"lark/apps/group/internal/service"
	historyclient "lark/apps/history/client"
	"lark/apps/internal/socialcache"
	userclient "lark/apps/user/client"
	"lark/domain/cache"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/common/xdi"
	"lark/pkg/common/xkfk"
	"lark/pkg/common/xrpc"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/eventwire"
	"lark/pkg/relationtip"
)

func NewApp(cfg *config.Config, options ...fx.Option) *fx.App {
	return fx.New(append(appOptions(cfg), options...)...)
}

func appOptions(cfg *config.Config) []fx.Option {
	return []fx.Option{
		fx.Supply(cfg),
		xdi.KafkaConsumerGroup(),
		xdi.KafkaProducer(cfg.Producer),
		xdi.Mysql(cfg.Mysql),

		xdi.RPCClient(cfg.GRPC.History.ServiceName, historyclient.NewMessageQueryClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.History.Timeout))),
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
			repo.NewGroupMemberBatchRepository,
			repo.NewUserProfileRepository,
			repo.NewConversationSyncPendingRepository,
			repo.NewUserListStateRepository,
			repo.NewUserConversationRepository,
			repo.NewGroupConfigRepository,
			repo.NewGroupNoticeRepository,
			repo.NewGroupRequestRepository,
			repo.NewConversationRepository,
			repo.NewConversationMemberRepository,
			query.NewGroupMemberSearchQuery,
			fx.Annotate(service.NewGroupService, fx.As(new(service.GroupService)), fx.As(fx.Self())),
			func(producer *xkfk.Producer) service.MemberBatchPublisher { return producer },
			server.NewServer,
		),
		fx.Invoke(initialize, socialcache.RegisterDeletes, server.RegisterLifecycle, service.RegisterMemberTasks),
	}
}

func initialize(cfg *config.Config) error { return xsnowflake.NewSnowflake(cfg.Node) }
