package service

import (
	"context"
	"log/slog"

	"go.uber.org/fx"

	"lark/apps/msg_store/internal/config"
	"lark/pkg/common/xkfk"
)

// RegisterLifecycle keeps application lifetime separate from message handling.
func RegisterLifecycle(lifecycle fx.Lifecycle, cfg *config.Config, store *Store, shutdown fx.Shutdowner, openConsumer xkfk.ConsumerGroupFactory) {
	var cancel context.CancelFunc
	var done chan struct{}
	lifecycle.Append(fx.Hook{
		OnStart: func(context.Context) error {
			consumer, err := openConsumer(&cfg.Consumer, store.consumeCommand)
			if err != nil {
				return err
			}
			ctx, stop := context.WithCancel(context.Background())
			cancel = stop
			done = make(chan struct{})
			consumer.StartContext(ctx)
			go func() {
				defer close(done)
				dispatched := make(chan struct{})
				go func() { defer close(dispatched); store.runOutbox(ctx) }()
				<-consumer.Done()
				if ctx.Err() == nil {
					slog.Error("message consumer stopped unexpectedly", "error", consumer.Err())
					_ = shutdown.Shutdown(fx.ExitCode(1))
				}
				stop()
				<-dispatched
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
