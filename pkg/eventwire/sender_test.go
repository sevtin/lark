package eventwire

import (
	"context"
	"errors"
	"google.golang.org/protobuf/proto"
	"lark/pkg/constant"
	event "lark/pkg/proto/pb_event"
	mq "lark/pkg/proto/pb_mq"
	"testing"
)

type senderPublisher struct {
	calls int
	err   error
	got   *mq.MQEvent
}

func (p *senderPublisher) EnQueueTopic(topic string, message proto.Message, key string) (int32, int64, error) {
	if topic != constant.KafkaTopicEvent || key != "99" {
		return 0, 0, errors.New("incorrect event routing")
	}
	p.calls++
	p.got = message.(*mq.MQEvent)
	return 0, 0, p.err
}
func TestSenderEncodesEventAndPreservesPublishError(t *testing.T) {
	failure := errors.New("broker unavailable")
	for _, publishErr := range []error{nil, failure} {
		publisher := &senderPublisher{err: publishErr}
		sender := &Sender{producer: publisher, newID: func() uint64 { return 99 }, nowMillis: func() int64 { return 1000 }}
		body := &event.GroupMemberRemovedEvent{ConvId: 9, MemberUid: 20, MemberVer: 4}
		err := sender.Send(t.Context(), []uint64{20}, 10, event.EventType_EVENT_TYPE_GROUP_MEMBER_REMOVED, body)
		if !errors.Is(err, publishErr) || publisher.calls != 1 {
			t.Fatalf("Send: %v, calls=%d", err, publisher.calls)
		}
		if publisher.got.Event.CreatedTs != 1000 || publisher.got.Event.OperatorUid != 10 || publisher.got.TargetUids[0] != 20 {
			t.Fatalf("envelope=%v", publisher.got)
		}
		var got event.GroupMemberRemovedEvent
		if err := proto.Unmarshal(publisher.got.Event.Body, &got); err != nil || !proto.Equal(&got, body) {
			t.Fatalf("body=%v error=%v", &got, err)
		}
	}
}
func TestSenderRejectsInvalidInputWithoutPublishing(t *testing.T) {
	p := new(senderPublisher)
	s := &Sender{producer: p, newID: func() uint64 { return 99 }, nowMillis: func() int64 { return 1000 }}
	if err := s.Send(t.Context(), nil, 10, event.EventType_EVENT_TYPE_GROUP_REQUEST, &event.GroupRequestEvent{RequestId: 1}); err == nil {
		t.Fatal("accepted empty targets")
	}
	if err := s.Send(t.Context(), []uint64{20}, 10, event.EventType_EVENT_TYPE_GROUP_REQUEST, nil); err == nil {
		t.Fatal("accepted nil body")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Send(ctx, []uint64{20}, 10, event.EventType_EVENT_TYPE_GROUP_REQUEST, &event.GroupRequestEvent{RequestId: 1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation=%v", err)
	}
	if p.calls != 0 {
		t.Fatal("invalid event published")
	}
}
