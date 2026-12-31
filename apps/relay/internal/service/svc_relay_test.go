package service

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/IBM/sarama"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_group"
	mq "lark/pkg/proto/pb_mq"
	msg "lark/pkg/proto/pb_msg"
)

type capturePublisher struct{ message *mq.MQRelay }

func (p *capturePublisher) EnQueue(message proto.Message, _ string) (int32, int64, error) {
	p.message = message.(*mq.MQRelay)
	return 0, 0, nil
}
func TestMemberLookupErrorsStopRelay(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
	}{
		{name: "missing conversation", err: status.Error(codes.NotFound, "conversation not found")},
		{name: "RPC failure", err: status.Error(codes.Internal, "database unavailable")},
		{name: "transport failure", err: errors.New("transport closed")},
	} {
		t.Run(test.name, func(t *testing.T) {
			members, err := NewMembers(&memberClient{list: func(context.Context, *pb.ListMembersReq) (*pb.ListMembersResp, error) {
				return nil, test.err
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer members.Close()
			publisher := new(capturePublisher)
			relay := NewRelay(members, publisher)
			data, err := proto.Marshal(&mq.MQMessage{MsgId: "event", MemberVer: 1, Msg: &msg.Message{ConvId: 42, ConvType: 2}})
			if err != nil {
				t.Fatal(err)
			}
			err = relay.Handle(t.Context(), constant.KafkaTopicMsgStore, &sarama.ConsumerMessage{Key: []byte("42"), Value: data})
			if err == nil || publisher.message != nil {
				t.Fatalf("unexpected relay result: err=%v published=%v", err, publisher.message)
			}
			if !errors.Is(err, test.err) {
				t.Fatalf("member lookup error changed: got %v, want %v", err, test.err)
			}
		})
	}
}
func TestDirectBroadcastRestrictsRecipientsWithoutMemberRPC(t *testing.T) {
	producer := new(capturePublisher)
	relay := &Relay{producer: producer}
	envelope := &mq.MQMessage{MsgId: "event", Msg: &msg.Message{ConvId: 42, ConvType: 1, SenderUid: 10, ReceiverUid: 20}, TargetUids: []int64{10, 20, 30}, ExcludedUids: []int64{10}}
	data, _ := proto.Marshal(envelope)
	if err := relay.Handle(context.Background(), constant.KafkaTopicMsgStore, &sarama.ConsumerMessage{Key: []byte(strconv.Itoa(42)), Value: data}); err != nil {
		t.Fatal(err)
	}
	if len(producer.message.MemberBitmap) != 0 || producer.message.MemberVer != 0 {
		t.Fatal("targeted relay carried member snapshot")
	}
	if targets := producer.message.Message.TargetUids; len(targets) != 1 || targets[0] != 20 {
		t.Fatal("recipient scope expanded")
	}
	if producer.message.Message.MsgId != "event" {
		t.Fatal("event identity changed")
	}
}

func TestFriendshipTipDeliversBothUsersWithSystemSender(t *testing.T) {
	producer := new(capturePublisher)
	relay := &Relay{producer: producer}
	envelope := &mq.MQMessage{MsgId: "event", MemberVer: 1, Msg: &msg.Message{ConvId: 42, ConvType: 1, Source: msg.MsgSource_MSG_SOURCE_SYSTEM, MsgType: msg.MsgType_MSG_TYPE_OPERATION_TIP, Body: []byte(`{"operation":9,"relation_tip":{"actor":{"uid":"10"},"members":[{"uid":"20"}]}}`)}}
	data, _ := proto.Marshal(envelope)
	if err := relay.Handle(t.Context(), constant.KafkaTopicMsgStore, &sarama.ConsumerMessage{Key: []byte("42"), Value: data}); err != nil {
		t.Fatal(err)
	}
	targets := producer.message.Message.TargetUids
	if len(targets) != 2 || targets[0] != 10 || targets[1] != 20 || producer.message.Message.Msg.SenderUid != 0 {
		t.Fatalf("lost friendship participant or system identity: %v", producer.message)
	}
}
