package service

import (
	"context"
	"log/slog"

	"go.uber.org/fx"

	"lark/apps/msg/internal/config"
	"lark/pkg/common/xkfk"
)

func RegisterBatchLifecycle(lifecycle fx.Lifecycle, cfg *config.Config, business MsgService, shutdown fx.Shutdowner, openConsumer xkfk.ConsumerGroupFactory) {
	s := business.(*msgService)
	var cancel context.CancelFunc
	var done chan struct{}
	lifecycle.Append(fx.Hook{
		OnStart: func(context.Context) error {
			consumer, err := openConsumer(&cfg.Consumer, s.consumeForwardTask)
			if err != nil {
				return err
			}
			ctx, stop := context.WithCancel(context.Background())
			cancel = stop
			done = make(chan struct{})
			consumer.StartContext(ctx)
			go func() {
				defer close(done)
				<-consumer.Done()
				if ctx.Err() == nil {
					slog.Error("batch forward consumer stopped", "error", consumer.Err())
					_ = shutdown.Shutdown(fx.ExitCode(1))
				}
				stop()
			}()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			if cancel == nil {
				return nil
			}
			cancel()
			select {
			case <-done:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
}
