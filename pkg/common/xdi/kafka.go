package xdi

import (
	"context"
	"fmt"

	"go.uber.org/fx"

	"lark/pkg/common/xkfk"
	"lark/pkg/conf"
)

// KafkaProducer owns one synchronous producer; dependent workers stop before it closes.
func KafkaProducer(cfg conf.KafkaProducer) fx.Option {
	return fx.Provide(kafkaProducerConstructor(cfg))
}

// NamedKafkaProducer 为不同Broker或凭证提供独立、具名的生产者；同一集群多topic复用KafkaProducer。
func NamedKafkaProducer(name string, cfg conf.KafkaProducer) fx.Option {
	return fx.Provide(fx.Annotate(kafkaProducerConstructor(cfg), fx.ResultTags(fmt.Sprintf("name:%q", name))))
}

func kafkaProducerConstructor(cfg conf.KafkaProducer) func(fx.Lifecycle) (*xkfk.Producer, error) {
	return func(lifecycle fx.Lifecycle) (*xkfk.Producer, error) {
		producer, err := xkfk.NewProducer(&cfg)
		if err != nil {
			return nil, err
		}
		lifecycle.Append(fx.Hook{OnStop: func(context.Context) error { producer.Close(); return nil }})
		return producer, nil
	}
}

// KafkaConsumerGroup supplies the factory; lifecycle hooks decide when to connect.
func KafkaConsumerGroup() fx.Option {
	return fx.Supply(xkfk.ConsumerGroupFactory(func(cfg *conf.KafkaConsumer, handler xkfk.ConsumerMessageHandler) (xkfk.ConsumerRunner, error) {
		return xkfk.NewConsumerGroup(cfg, handler)
	}))
}
