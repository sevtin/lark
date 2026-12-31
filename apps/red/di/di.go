package di

import (
	"go.uber.org/fx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	friendclient "lark/apps/friend/client"
	groupclient "lark/apps/group/client"
	historyclient "lark/apps/history/client"
	"lark/apps/internal/funding"
	"lark/apps/red/internal/config"
	"lark/apps/red/internal/server"
	"lark/apps/red/internal/service"
	userclient "lark/apps/user/client"
	"lark/domain/cache"
	"lark/domain/repo"
	"lark/pkg/common/xdi"
	"lark/pkg/common/xkfk"
	"lark/pkg/common/xrpc"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/paysecurity"
	"lark/pkg/walletledger"
)

func NewApp(cfg *config.Config, options ...fx.Option) *fx.App {
	base := []fx.Option{
		fx.Supply(cfg), xdi.Mysql(cfg.Mysql), xdi.Redis(cfg.Redis), xdi.KafkaProducer(cfg.Producer), xdi.Registry(cfg.Etcd, cfg.Namespace),
		xdi.RPCClient(cfg.GRPC.User.ServiceName, userclient.NewUserClient, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.User.Timeout))),
		xdi.RPCClient(cfg.GRPC.Group.ServiceName, groupclient.NewGroupClient, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Group.Timeout))),
		xdi.RPCClient(cfg.GRPC.Friend.ServiceName, friendclient.NewFriendClient, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Friend.Timeout))),
		xdi.RPCClient(cfg.GRPC.History.ServiceName, historyclient.NewMessageQueryClient, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.History.Timeout))),
		fx.Provide(
			repo.NewWalletRepository,
			repo.NewWalletSecurityRepository,
			repo.NewWalletFlowRepository,
			repo.NewWalletOutboxRepository,
			repo.NewRedEnvelopeRepository,
			repo.NewRedEnvelopeShareRepository,
			repo.NewRedEnvelopeReceiverRepository,
			repo.NewRedEnvelopeClaimRepository,
			cache.NewPaymentGuard, cache.NewFundingExpiry, cache.NewEnvelopeClaims,
			paysecurity.New, walletledger.New, funding.NewAuthorizer, funding.NewRecorder, funding.NewDispatcher,
			func(producer *xkfk.Producer) funding.TopicPublisher { return producer },
			service.NewRedService, server.NewServer,
		),
		fx.Invoke(func(cfg *config.Config) error { return xsnowflake.NewSnowflake(cfg.Node) }, service.RegisterLifecycle, server.RegisterLifecycle),
	}
	return fx.New(append(base, options...)...)
}
