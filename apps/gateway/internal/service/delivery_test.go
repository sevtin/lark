package service

import (
	"context"
	"errors"
	"testing"

	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"

	"github.com/RoaringBitmap/roaring/v2/roaring64"
	"github.com/bytedance/sonic"
)

type testMatchedSender struct {
	calls   int
	send    func(context.Context, func(int64) bool, []byte) (int, int, error)
	targets func(context.Context, []int64, []byte) (int, int, error)
}

func (s *testMatchedSender) SendToUsers(ctx context.Context, userIDs []int64, payload []byte) (int, int, error) {
	s.calls++
	return s.targets(ctx, userIDs, payload)
}

func (s *testMatchedSender) SendToMatching(ctx context.Context, match func(int64) bool, payload []byte) (int, int, error) {
	s.calls++
	return s.send(ctx, match, payload)
}

func TestWebSocketDeliveryEncodesOnlyMessageOnce(t *testing.T) {
	message := &mq.MQMessage{MsgId: "outer-event", Msg: &pb.Message{ConvId: 99, SenderUid: 10}}
	sender := &testMatchedSender{send: func(_ context.Context, match func(int64) bool, payload []byte) (int, int, error) {
		if !match(10) || !match(20) || match(0) || match(-1) || match(30) {
			t.Fatal("delivery predicate expanded recipient scope")
		}
		var decoded pb.Message
		if err := sonic.Unmarshal(payload, &decoded); err != nil || decoded.ConvId != 99 || decoded.SenderUid != 10 {
			t.Fatalf("payload is not MQMessage.msg: %s: %v", payload, err)
		}
		return 3, 3, nil
	}}
	if err := (&WebSocketDelivery{sender: sender}).Deliver(context.Background(), message, roaring64.BitmapOf(0, 10, 20)); err != nil {
		t.Fatal(err)
	}
	if sender.calls != 1 {
		t.Fatalf("send calls=%d, want one shared payload publication", sender.calls)
	}
}

func TestWebSocketDeliveryRejectsPartialAdmission(t *testing.T) {
	for _, result := range [][2]int{{0, 0}, {3, 3}, {3, 1}, {3, 0}} {
		sender := &testMatchedSender{send: func(context.Context, func(int64) bool, []byte) (int, int, error) {
			return result[0], result[1], nil
		}}
		err := (&WebSocketDelivery{sender: sender}).Deliver(context.Background(), &mq.MQMessage{Msg: &pb.Message{ConvId: 99}}, roaring64.BitmapOf(10))
		if (err != nil) != (result[0] > result[1]) {
			t.Fatalf("admission=%v error=%v", result, err)
		}
	}
}

func TestTargetedDeliveryUsesDirectUserLookups(t *testing.T) {
	sender := &testMatchedSender{targets: func(_ context.Context, ids []int64, payload []byte) (int, int, error) {
		if len(ids) != 2 || ids[0] != 10 || ids[1] != 20 || len(payload) == 0 {
			t.Fatalf("incorrect effective target list: %v", ids)
		}
		return 3, 3, nil
	}}
	message := &mq.MQMessage{Msg: &pb.Message{ConvId: 99}, TargetUids: []int64{10, 20, 30}}
	if err := (&WebSocketDelivery{sender: sender}).Deliver(context.Background(), message, roaring64.BitmapOf(10, 20)); err != nil {
		t.Fatal(err)
	}
	if sender.calls != 1 {
		t.Fatalf("targeted send calls=%d", sender.calls)
	}
}

func TestWebSocketDeliveryCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sender := new(testMatchedSender)
	err := (&WebSocketDelivery{sender: sender}).Deliver(ctx, &mq.MQMessage{Msg: &pb.Message{ConvId: 99}}, roaring64.BitmapOf(10))
	if !errors.Is(err, context.Canceled) || sender.calls != 0 {
		t.Fatal("cancelled delivery published messages")
	}
}
