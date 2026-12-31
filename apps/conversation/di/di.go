package di

import (
	"go.uber.org/fx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"lark/apps/conversation/internal/config"
	"lark/apps/conversation/internal/server"
	"lark/apps/conversation/internal/service"
	historyclient "lark/apps/history/client"
	"lark/domain/cache"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/common/xdi"
	"lark/pkg/common/xrpc"
	"lark/pkg/convsync"
)

func NewApp(cfg *config.Config, options ...fx.Option) *fx.App {
	return fx.New(append(appOptions(cfg), options...)...)
}

func appOptions(cfg *config.Config) []fx.Option {
	return []fx.Option{
		fx.Supply(cfg),
		xdi.Mysql(cfg.Mysql),
		xdi.RPCClient(cfg.GRPC.History.ServiceName, historyclient.NewMessageQueryClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.History.Timeout))),
		xdi.Redis(cfg.Redis),
		xdi.KafkaConsumerGroup(),
		xdi.Registry(cfg.Etcd, cfg.Namespace),
		fx.Provide(
			repo.NewConversationRepository,
			repo.NewServiceStateRepository,
			repo.NewUserConversationRepository,
			repo.NewConversationPublicActivityRepository,
			repo.NewConversationPersonalActivityRepository,
			query.NewConversationActivityQuery,
			service.NewConversationActivity,
			repo.NewConversationSyncPendingRepository,
			convsync.NewIndex,
			cache.NewConversationSyncCursorCache,
			fx.Annotate(query.NewConversationSyncQuery, fx.As(new(service.ChatSyncPager))),
			func(index *convsync.Index) repo.ConversationSyncClockRepository { return index.Clock },
			func(index *convsync.Index) repo.ConversationSyncChangeRepository { return index.Changes },
			cache.NewConversationProjectionCache,
			cache.NewConversationListCache,
			cache.NewConversationActivityPageCache,
			repo.NewConversationMemberRepository,
			service.NewConversationService,
			server.NewServer,
		),
		fx.Invoke(convsync.RegisterLifecycle, service.RegisterActivityLifecycle, server.RegisterLifecycle),
	}
}
