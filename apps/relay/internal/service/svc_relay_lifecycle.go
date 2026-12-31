package service

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/IBM/sarama"
	"go.uber.org/fx"
	"lark/apps/relay/internal/config"
	"lark/pkg/common/xkfk"
	"lark/pkg/constant"
)

func RegisterLifecycle(lifecycle fx.Lifecycle, cfg *config.Config, relay *Relay, events *EventRelay, members *Members, shutdown fx.Shutdowner, openConsumer xkfk.ConsumerGroupFactory) {
	lifecycle.Append(fx.Hook{OnStop: func(context.Context) error { members.Close(); return nil }})
	var consumer xkfk.ConsumerRunner
	lifecycle.Append(fx.Hook{
		OnStart: func(context.Context) error {
			if len(cfg.Consumer.Topic) != 2 || !slices.Contains(cfg.Consumer.Topic, constant.KafkaTopicMsgStore) || !slices.Contains(cfg.Consumer.Topic, constant.KafkaTopicEvent) || cfg.Consumer.GroupID == "" {
				return fmt.Errorf("relay requires %s, %s and a consumer group", constant.KafkaTopicMsgStore, constant.KafkaTopicEvent)
			}
			var err error
			consumer, err = openConsumer(&cfg.Consumer, func(ctx context.Context, topic string, record *sarama.ConsumerMessage) error {
				if topic == constant.KafkaTopicEvent {
					return events.Handle(ctx, topic, record)
				}
				return relay.Handle(ctx, topic, record)
			})
			if err != nil {
				return err
			}
			consumer.StartContext(context.Background())
			go func() {
				<-consumer.Done()
				if consumer.Err() != nil {
					slog.Error("relay consumer stopped", "error", consumer.Err())
					_ = shutdown.Shutdown(fx.ExitCode(1))
				}
			}()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			if consumer != nil {
				done := make(chan struct{})
				go func() { consumer.Close(); close(done) }()
				select {
				case <-done:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		},
	})
}
