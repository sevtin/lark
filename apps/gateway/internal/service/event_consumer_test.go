package service

import (
	"context"
	"errors"
	"testing"

	"github.com/IBM/sarama"
	"google.golang.org/protobuf/proto"

	"lark/pkg/constant"
	event "lark/pkg/proto/pb_event"
	mq "lark/pkg/proto/pb_mq"
)

type eventDeliveryStub struct {
	message *mq.MQEvent
	err     error
}

func (d *eventDeliveryStub) DeliverEvent(_ context.Context, message *mq.MQEvent) error {
	d.message = message
	return d.err
}

func TestEventConsumerDeliversEnvelopeAndPropagatesFailure(t *testing.T) {
	message := &mq.MQEvent{TargetUids: []uint64{10}, Event: &event.Event{
		EventId: 99, EventType: event.EventType_EVENT_TYPE_TYPING, Body: []byte{0x08, 0x01},
	}}
	data, err := proto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("queue full")
	for _, deliveryError := range []error{nil, failure} {
		delivery := &eventDeliveryStub{err: deliveryError}
		consumer := NewEventConsumer(delivery)
		err := consumer.Handle(t.Context(), constant.KafkaTopicEventRelay, &sarama.ConsumerMessage{Key: []byte("99"), Value: data})
		if !errors.Is(err, deliveryError) || !proto.Equal(delivery.message, message) {
			t.Fatalf("delivered = %v, error = %v", delivery.message, err)
		}
	}
}

func TestEventConsumerRejectsInvalidInputAndCancellation(t *testing.T) {
	delivery := new(eventDeliveryStub)
	consumer := NewEventConsumer(delivery)
	for _, topic := range []string{constant.KafkaTopicEventRelay, constant.KafkaTopicRelay} {
		if err := consumer.Handle(t.Context(), topic, &sarama.ConsumerMessage{Value: []byte{0xff}}); err == nil {
			t.Fatal("accepted invalid input")
		}
	}
	if err := consumer.Handle(t.Context(), constant.KafkaTopicEventRelay, nil); err == nil {
		t.Fatal("accepted nil record")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := consumer.Handle(ctx, constant.KafkaTopicEventRelay, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled event: %v", err)
	}
	if delivery.message != nil {
		t.Fatal("invalid input was delivered")
	}
}
