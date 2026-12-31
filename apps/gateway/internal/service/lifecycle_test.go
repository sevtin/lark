package service

import (
	"context"
	"errors"
	"github.com/IBM/sarama"
	"google.golang.org/protobuf/proto"
	"lark/pkg/constant"
	event "lark/pkg/proto/pb_event"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
	"testing"

	"go.uber.org/fx/fxtest"

	"lark/apps/gateway/internal/config"
	"lark/pkg/common/xkfk"
	"lark/pkg/conf"
)

type gatewayConsumerStub struct {
	done    chan struct{}
	started bool
}

func (s *gatewayConsumerStub) StartContext(context.Context) { s.started = true }
func (s *gatewayConsumerStub) Done() <-chan struct{}        { return s.done }
func (s *gatewayConsumerStub) Err() error                   { return nil }
func (s *gatewayConsumerStub) Close()                       { close(s.done) }

func TestConsumerLifecycleUsesFactoryOnStart(t *testing.T) {
	cfg := &config.Config{Consumer: conf.KafkaConsumer{Topic: []string{constant.KafkaTopicRelay, constant.KafkaTopicEventRelay}, GroupID: "test"}}
	failure := errors.New("broker unavailable")
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "successful startup and shutdown"},
		{name: "startup error", err: failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lifecycle := fxtest.NewLifecycle(t)
			runner := &gatewayConsumerStub{done: make(chan struct{})}
			opens := 0
			RegisterLifecycle(lifecycle, cfg, &Consumer{}, &EventConsumer{}, nil, func(got *conf.KafkaConsumer, handle xkfk.ConsumerMessageHandler) (xkfk.ConsumerRunner, error) {
				opens++
				if got.GroupID != "test" || handle == nil {
					t.Fatal("factory did not receive configuration and message handler")
				}
				return runner, tc.err
			})
			if opens != 0 {
				t.Fatal("consumer opened before startup")
			}
			if err := lifecycle.Start(t.Context()); !errors.Is(err, tc.err) {
				t.Fatalf("Start() = %v, want %v", err, tc.err)
			}
			if opens != 1 || runner.started != (tc.err == nil) {
				t.Fatalf("factory opens = %d, consumer started = %t", opens, runner.started)
			}
			if tc.err == nil {
				lifecycle.RequireStop()
				select {
				case <-runner.Done():
				default:
					t.Fatal("consumer remained open after shutdown")
				}
			}
		})
	}
}

func TestSingleConsumerRoutesChatAndEventTopics(t *testing.T) {
	cfg := &config.Config{Consumer: conf.KafkaConsumer{Topic: []string{constant.KafkaTopicRelay, constant.KafkaTopicEventRelay}, GroupID: "gateway-test"}}
	lifecycle := fxtest.NewLifecycle(t)
	runner := &gatewayConsumerStub{done: make(chan struct{})}
	messages := new(capturedDelivery)
	events := new(eventDeliveryStub)
	var route xkfk.ConsumerMessageHandler
	opens := 0
	RegisterLifecycle(lifecycle, cfg, NewConsumer(messages), NewEventConsumer(events), nil, func(input *conf.KafkaConsumer, handler xkfk.ConsumerMessageHandler) (xkfk.ConsumerRunner, error) {
		opens++
		if len(input.Topic) != 2 {
			t.Fatal("both topics must share the subscription")
		}
		route = handler
		return runner, nil
	})
	lifecycle.RequireStart()
	defer lifecycle.RequireStop()
	chat, err := proto.Marshal(&mq.MQRelay{Message: &mq.MQMessage{MsgId: "message", TargetUids: []int64{10}, Msg: &pb.Message{ConvId: 9}}})
	if err != nil {
		t.Fatal(err)
	}
	notice, err := proto.Marshal(&mq.MQEvent{TargetUids: []uint64{10}, Event: &event.Event{EventId: 99, EventType: event.EventType_EVENT_TYPE_READ, Body: []byte{8, 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := route(t.Context(), constant.KafkaTopicRelay, &sarama.ConsumerMessage{Key: []byte("9"), Value: chat}); err != nil {
		t.Fatal(err)
	}
	if err := route(t.Context(), constant.KafkaTopicEventRelay, &sarama.ConsumerMessage{Key: []byte("99"), Value: notice}); err != nil {
		t.Fatal(err)
	}
	if opens != 1 || messages.message == nil || events.message == nil {
		t.Fatalf("opens=%d chat=%v event=%v", opens, messages.message, events.message)
	}
}
