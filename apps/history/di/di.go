package di

import (
	"context"
	"go.uber.org/fx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	friend_client "lark/apps/friend/client"
	group_client "lark/apps/group/client"
	"lark/apps/history/internal/config"
	"lark/apps/history/internal/server"
	"lark/apps/history/internal/service"
	user_client "lark/apps/user/client"
	"lark/domain/cache"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/common/xdi"
	"lark/pkg/common/xrpc"
	"lark/pkg/messagesync"
)

func NewApp(cfg *config.Config, options ...fx.Option) *fx.App {
	base := []fx.Option{
		fx.Supply(cfg),
		xdi.Mysql(cfg.Mysql),
		xdi.Redis(cfg.Redis),
		xdi.Registry(cfg.Etcd, cfg.Namespace),
		xdi.RPCClient(cfg.GRPC.Friend.ServiceName, friend_client.NewFriendClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Friend.Timeout)),
		),
		xdi.RPCClient(cfg.GRPC.Group.ServiceName, group_client.NewGroupClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Group.Timeout)),
		),
		xdi.RPCClient(cfg.GRPC.User.ServiceName, user_client.NewUserClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.User.Timeout))),
		fx.Provide(
			repo.NewConversationSyncClockRepository,
			repo.NewConversationSyncChangeRepository,
			repo.NewMessageCommitHeadRepository,
			repo.NewServiceStateRepository,
			service.NewMessageQueryService,
			func() (*messagesync.Tokens, error) { return messagesync.NewTokens(cfg.ServiceSecret) },
			repo.NewMessageRequestReceiptRepository,
			repo.NewMessageRepository,
			repo.NewMessageChangeRepository,
			repo.NewMessagePinRepository,
			repo.NewMessageReadStateRepository,
			query.NewMessageCountQuery,
			query.NewHistoryPositionQuery,
			query.NewMessagePreviewQuery,
			repo.NewMessageUserRuleRepository,
			repo.NewMessageUserDeleteRepository,
			cache.NewMessageCache,
			cache.NewHistoryWindowCache,
			service.NewHistoryService,
			server.NewServer,
		),
		fx.Invoke(func(lifecycle fx.Lifecycle, window cache.HistoryWindowCache) {
			lifecycle.Append(fx.Hook{OnStop: func(context.Context) error {
				window.Close()
				return nil
			}})
		}),
		fx.Invoke(func(lifecycle fx.Lifecycle, bodies cache.MessageCache) {
			lifecycle.Append(fx.Hook{OnStop: func(context.Context) error {
				bodies.Close()
				return nil
			}})
		}),
		fx.Invoke(server.RegisterLifecycle),
	}
	return fx.New(append(base, options...)...)
}
