package service

import (
	"context"
	"fmt"

	"github.com/IBM/sarama"

	"lark/pkg/constant"
	"lark/pkg/eventwire"
	mq "lark/pkg/proto/pb_mq"
)

type EventDelivery interface {
	DeliverEvent(ctx context.Context, message *mq.MQEvent) error
}

type EventConsumer struct{ delivery EventDelivery }

func NewEventConsumer(delivery EventDelivery) *EventConsumer {
	return &EventConsumer{delivery: delivery}
}

func (s *EventConsumer) Handle(ctx context.Context, topic string, record *sarama.ConsumerMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if topic != constant.KafkaTopicEventRelay || record == nil {
		return fmt.Errorf("invalid gateway event topic or record")
	}
	message, err := eventwire.Decode(record.Value, record.Key)
	if err != nil {
		return fmt.Errorf("read %s: %w", constant.KafkaTopicEventRelay, err)
	}
	return s.delivery.DeliverEvent(ctx, message)
}
