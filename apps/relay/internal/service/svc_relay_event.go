package service

import (
	"context"
	"fmt"

	"github.com/IBM/sarama"

	"lark/pkg/constant"
	"lark/pkg/eventwire"
)

// EventRelay 只转发生产者明确指定接收人的事件。
type EventRelay struct{ producer eventwire.Publisher }

func NewEventRelay(producer eventwire.Publisher) *EventRelay {
	return &EventRelay{producer: producer}
}

func (s *EventRelay) Handle(ctx context.Context, topic string, record *sarama.ConsumerMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if topic != constant.KafkaTopicEvent || record == nil {
		return fmt.Errorf("invalid event relay topic or record")
	}
	message, err := eventwire.Decode(record.Value, record.Key)
	if err != nil {
		return fmt.Errorf("read %s: %w", constant.KafkaTopicEvent, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, _, err := s.producer.EnQueueTopic(constant.KafkaTopicEventRelay, message, string(record.Key)); err != nil {
		return fmt.Errorf("publish %s: %w", constant.KafkaTopicEventRelay, err)
	}
	return nil
}
