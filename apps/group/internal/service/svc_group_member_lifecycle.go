package service

import (
	"context"
	"log/slog"

	"go.uber.org/fx"

	"lark/apps/group/internal/config"
	"lark/pkg/common/xkfk"
)

func RegisterMemberTasks(lifecycle fx.Lifecycle, cfg *config.Config, s *groupService, producer MemberBatchPublisher, shutdown fx.Shutdowner, openConsumer xkfk.ConsumerGroupFactory) {
	var cancel context.CancelFunc
	var done chan struct{}
	lifecycle.Append(fx.Hook{
		OnStart: func(context.Context) error {
			consumer, err := openConsumer(&cfg.Consumer, s.consumeMemberBatch)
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
				go func() { defer close(dispatched); s.dispatchMemberBatches(ctx, producer) }()
				<-consumer.Done()
				if ctx.Err() == nil {
					slog.Error("group member consumer stopped", "error", consumer.Err())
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
