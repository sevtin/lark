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

type eventPublisherStub struct {
	message proto.Message
	key     string
	err     error
}

func (p *eventPublisherStub) EnQueueTopic(topic string, message proto.Message, key string) (int32, int64, error) {
	p.message, p.key = message, key
	return 0, 0, p.err
}

func TestEventRelayPreservesEnvelopeAndPublishFailure(t *testing.T) {
	message := &mq.MQEvent{TargetUids: []uint64{10, 20}, Event: &event.Event{
		EventId: 99, EventType: event.EventType_EVENT_TYPE_TYPING, Body: []byte{0x08, 0x01},
	}}
	data, err := proto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("broker unavailable")
	for _, publishError := range []error{nil, failure} {
		publisher := &eventPublisherStub{err: publishError}
		relay := NewEventRelay(publisher)
		err := relay.Handle(t.Context(), constant.KafkaTopicEvent, &sarama.ConsumerMessage{Key: []byte("99"), Value: data})
		if !errors.Is(err, publishError) || publisher.key != "99" || !proto.Equal(publisher.message, message) {
			t.Fatalf("forwarded message = %v, key = %q, error = %v", publisher.message, publisher.key, err)
		}
	}
}

func TestEventRelayRejectsInvalidInputAndCancellation(t *testing.T) {
	publisher := new(eventPublisherStub)
	relay := NewEventRelay(publisher)
	for _, topic := range []string{constant.KafkaTopicEvent, constant.KafkaTopicMsgStore} {
		if err := relay.Handle(t.Context(), topic, &sarama.ConsumerMessage{Value: []byte{0xff}}); err == nil {
			t.Fatal("accepted invalid input")
		}
	}
	if err := relay.Handle(t.Context(), constant.KafkaTopicEvent, nil); err == nil {
		t.Fatal("accepted nil record")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := relay.Handle(ctx, constant.KafkaTopicEvent, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled event: %v", err)
	}
	if publisher.message != nil {
		t.Fatal("invalid input was published")
	}
}
