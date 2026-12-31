package di

import (
	"go.uber.org/fx"

	"lark/apps/gateway/internal/config"
	"lark/apps/gateway/internal/server"
	"lark/apps/gateway/internal/service"
	"lark/pkg/common/xdi"
)

func NewApp(cfg *config.Config, options ...fx.Option) *fx.App {
	base := []fx.Option{
		fx.Supply(cfg),
		xdi.KafkaConsumerGroup(),
		xdi.WsTokens(cfg.WsToken),
		fx.Provide(server.NewServer,
			fx.Annotate(service.NewWebSocketDelivery, fx.As(new(service.Delivery))),
			service.NewConsumer,
			fx.Annotate(service.NewWebSocketEventDelivery, fx.As(new(service.EventDelivery))),
			service.NewEventConsumer),
		// 先监听，再消费；停止时反向执行，先退出消费者，再关闭长连接。
		fx.Invoke(server.RegisterLifecycle, service.RegisterLifecycle),
	}
	return fx.New(append(base, options...)...)
}
