package service

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"

	event "lark/pkg/proto/pb_event"
	mq "lark/pkg/proto/pb_mq"
)

func TestEventDeliverySendsOnlyEventAndHandlesAdmission(t *testing.T) {
	message := &mq.MQEvent{TargetUids: []uint64{10, 20}, Event: &event.Event{
		EventId: 99, EventType: event.EventType_EVENT_TYPE_READ, Body: []byte{0x08, 0x01},
	}}
	failure := errors.New("send canceled")
	for _, tc := range []struct {
		name   string
		online int
		queued int
		err    error
	}{
		{name: "offline"},
		{name: "all online devices", online: 3, queued: 3},
		{name: "partial admission", online: 3, queued: 1},
		{name: "sender failure", err: failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sender := &testMatchedSender{targets: func(_ context.Context, ids []int64, payload []byte) (int, int, error) {
				if len(ids) != 2 || ids[0] != 10 || ids[1] != 20 {
					t.Fatalf("recipient scope changed: %v", ids)
				}
				var got event.Event
				if err := sonic.Unmarshal(payload, &got); err != nil || !proto.Equal(&got, message.Event) {
					t.Fatalf("event payload: %s, error: %v", payload, err)
				}
				var fields map[string]any
				if err := sonic.Unmarshal(payload, &fields); err != nil || fields["target_uids"] != nil || fields["event"] != nil {
					t.Fatalf("MQ routing leaked into client payload: %s", payload)
				}
				return tc.online, tc.queued, tc.err
			}}
			err := (&WebSocketEventDelivery{sender: sender}).DeliverEvent(t.Context(), message)
			if (err != nil) != (tc.err != nil || tc.queued < tc.online) || sender.calls != 1 {
				t.Fatalf("delivery error = %v, calls = %d", err, sender.calls)
			}
			if tc.err != nil && !errors.Is(err, tc.err) {
				t.Fatalf("lost sender error: %v", err)
			}
		})
	}
}

func TestEventDeliveryRejectsInvalidRecipientsBeforeSending(t *testing.T) {
	sender := new(testMatchedSender)
	delivery := &WebSocketEventDelivery{sender: sender}
	for _, message := range []*mq.MQEvent{
		nil, {}, {Event: &event.Event{}},
		{Event: &event.Event{}, TargetUids: []uint64{0}},
		{Event: &event.Event{}, TargetUids: []uint64{10, math.MaxInt64 + 1}},
	} {
		if err := delivery.DeliverEvent(t.Context(), message); err == nil {
			t.Fatal("accepted invalid delivery")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := delivery.DeliverEvent(ctx, &mq.MQEvent{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error: %v", err)
	}
	if sender.calls != 0 {
		t.Fatal("invalid delivery reached sender")
	}
}
