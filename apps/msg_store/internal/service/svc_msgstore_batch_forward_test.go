package service

import (
	"context"
	"errors"
	"google.golang.org/protobuf/proto"
	"lark/pkg/constant"
	event "lark/pkg/proto/pb_event"
	mq "lark/pkg/proto/pb_mq"
	"testing"
)

type batchCompletionPublisher struct {
	calls  int
	err    error
	events []*mq.MQEvent
}

func (p *batchCompletionPublisher) EnQueueTopic(topic string, message proto.Message, key string) (int32, int64, error) {
	if topic != constant.KafkaTopicEvent || key != "99" {
		panic("invalid completion route")
	}
	p.calls++
	p.events = append(p.events, proto.Clone(message).(*mq.MQEvent))
	return 0, 0, p.err
}
func TestForwardBatchFailureDoesNotBlockLaterBatchAndOnlyLastNotifies(t *testing.T) {
	publisher := new(batchCompletionPublisher)
	store := NewStore(Dependencies{EventPublisher: publisher})
	store.nowMillis = func() int64 { return 1234 }
	batch := writeTestBatch(2)
	writes := 0
	apply := func(context.Context, *mq.MQBatchForwardBatch) error {
		writes++
		if writes == 1 {
			return errors.New("failed first batch")
		}
		return nil
	}
	if err := store.applyForwardBatch(t.Context(), batch, apply); err != nil {
		t.Fatal(err)
	}
	if publisher.calls != 0 {
		t.Fatal("non-last batch emitted completion")
	}
	batch.LastBatch = true
	if err := store.applyForwardBatch(t.Context(), batch, apply); err != nil {
		t.Fatal(err)
	}
	if writes != 2 || publisher.calls != 1 {
		t.Fatal("failed batch blocked later processing")
	}
	notice := publisher.events[0]
	if len(notice.TargetUids) != 1 || notice.TargetUids[0] != 42 || notice.Event.EventType != event.EventType_EVENT_TYPE_BATCH_FORWARD_COMPLETED {
		t.Fatal("completion audience/type mismatch")
	}
	body := new(event.BatchForwardCompletedEvent)
	if err := proto.Unmarshal(notice.Event.Body, body); err != nil {
		t.Fatal(err)
	}
	if body.RequestUuid != batch.RequestUuid || body.CompletedTs != 1234 || body.TargetCount != 2 {
		t.Fatalf("completion=%v", body)
	}
}
func TestForwardEmptyLastBatchAndBestEffortEvent(t *testing.T) {
	publisher := &batchCompletionPublisher{err: errors.New("broker offline")}
	store := NewStore(Dependencies{EventPublisher: publisher})
	store.nowMillis = func() int64 { return 1234 }
	batch := writeTestBatch(1)
	batch.Targets = nil
	batch.LastBatch = true
	apply := func(context.Context, *mq.MQBatchForwardBatch) error { return nil }
	if err := store.applyForwardBatch(t.Context(), batch, apply); err != nil {
		t.Fatalf("notification failure should not retry writes: %v", err)
	}
	publisher.err = nil
	if err := store.applyForwardBatch(t.Context(), batch, apply); err != nil {
		t.Fatal(err)
	}
	if publisher.events[0].Event.EventId != publisher.events[1].Event.EventId {
		t.Fatal("event retry identity changed")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := store.applyForwardBatch(ctx, batch, apply); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel=%v", err)
	}
	if publisher.calls != 2 {
		t.Fatal("cancelled batch notified completion")
	}
}

func TestFailedLastBatchStillAttemptsCompletion(t *testing.T) {
	publisher := new(batchCompletionPublisher)
	store := NewStore(Dependencies{EventPublisher: publisher})
	store.nowMillis = func() int64 { return 1234 }
	batch := writeTestBatch(1)
	batch.LastBatch = true
	if err := store.applyForwardBatch(t.Context(), batch, func(context.Context, *mq.MQBatchForwardBatch) error { return errors.New("last batch write failed") }); err != nil {
		t.Fatal(err)
	}
	if publisher.calls != 1 {
		t.Fatal("failed last batch did not attempt completion notification")
	}
}
