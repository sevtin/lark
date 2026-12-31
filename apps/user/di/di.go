package di

import (
	"go.uber.org/fx"

	"lark/apps/internal/socialcache"
	"lark/apps/user/internal/config"
	"lark/apps/user/internal/server"
	"lark/apps/user/internal/service"
	"lark/domain/cache"
	"lark/domain/repo"
	"lark/pkg/common/xdi"
	"lark/pkg/common/xjwt"
	"lark/pkg/common/xsnowflake"
)

func NewApp(cfg *config.Config, options ...fx.Option) *fx.App {
	return fx.New(append(appOptions(cfg), options...)...)
}

func appOptions(cfg *config.Config) []fx.Option {
	return []fx.Option{
		fx.Supply(cfg),
		xdi.Mysql(cfg.Mysql),
		xdi.Redis(cfg.Redis),
		xdi.Registry(cfg.Etcd, cfg.Namespace),
		xdi.Tokens(cfg.Token),
		xdi.WsTokens(cfg.WsToken),
		fx.Provide(
			repo.NewUserAccountRepository,
			repo.NewUserProfileRepository,
			repo.NewUserConfigRepository,
			repo.NewFriendRepository,
			repo.NewUserBlockRepository,
			repo.NewUserSessionRepository,
			repo.NewWalletRepository,
			repo.NewWalletSecurityRepository,
			cache.NewSocialQueryCache,
			cache.NewUserCodeCache,
			cache.NewUserSessionCache,
			service.NewCodeSender,
			func(manager *xjwt.TokenManager) service.AccessTokenIssuer { return manager },
			func(manager *xjwt.WsTokenManager) service.WebSocketTokenIssuer { return manager },
			service.NewUserService,
			server.NewServer,
		),
		fx.Invoke(initialize, socialcache.RegisterDeletes, server.RegisterLifecycle),
	}
}

func initialize(cfg *config.Config) error {
	return xsnowflake.NewSnowflake(cfg.Node)
}
