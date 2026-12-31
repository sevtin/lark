package service

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/IBM/sarama"
	"go.uber.org/fx"
	"lark/apps/gateway/internal/config"
	"lark/pkg/common/xkfk"
	"lark/pkg/constant"
)

func RegisterLifecycle(lifecycle fx.Lifecycle, cfg *config.Config, handler *Consumer, events *EventConsumer, shutdown fx.Shutdowner, openConsumer xkfk.ConsumerGroupFactory) {
	var consumer xkfk.ConsumerRunner
	lifecycle.Append(fx.Hook{
		OnStart: func(context.Context) error {
			if len(cfg.Consumer.Topic) != 2 || !slices.Contains(cfg.Consumer.Topic, constant.KafkaTopicRelay) || !slices.Contains(cfg.Consumer.Topic, constant.KafkaTopicEventRelay) || cfg.Consumer.GroupID == "" {
				return fmt.Errorf("gateway requires %s, %s and a per-instance consumer group", constant.KafkaTopicRelay, constant.KafkaTopicEventRelay)
			}
			var err error
			consumer, err = openConsumer(&cfg.Consumer, func(ctx context.Context, topic string, record *sarama.ConsumerMessage) error {
				if topic == constant.KafkaTopicEventRelay {
					return events.Handle(ctx, topic, record)
				}
				return handler.Handle(ctx, topic, record)
			})
			if err != nil {
				return err
			}
			consumer.StartContext(context.Background())
			go func() {
				<-consumer.Done()
				if consumer.Err() != nil {
					slog.Error("gateway consumer stopped", "error", consumer.Err())
					_ = shutdown.Shutdown(fx.ExitCode(1))
				}
			}()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			if consumer == nil {
				return nil
			}
			done := make(chan struct{})
			go func() { consumer.Close(); close(done) }()
			select {
			case <-done:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
}
