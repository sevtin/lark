package di

import (
	"go.uber.org/fx"

	"lark/apps/oss/internal/config"
	"lark/apps/oss/internal/server"
	"lark/apps/oss/internal/service"
	"lark/apps/oss/internal/storage"
	"lark/pkg/common/xdi"
)

func NewApp(cfg *config.Config, options ...fx.Option) *fx.App {
	base := []fx.Option{
		fx.Supply(cfg),
		xdi.Registry(cfg.Etcd, cfg.Namespace),
		fx.Provide(
			storage.NewLocal,
			fx.Annotate(service.NewOSSService, fx.From(new(*storage.Local))),
			server.NewServer,
			server.NewHTTPServer,
		),
		fx.Invoke(server.RegisterLifecycle, server.RegisterHTTPLifecycle),
	}
	return fx.New(append(base, options...)...)
}
