package msgwire

import (
	"testing"

	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"

	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func relationEnvelope(t *testing.T, operation pb.MsgOperation, convType uint32) *mq.MQMessage {
	t.Helper()
	id := "11111111-1111-4111-8111-111111111111"
	data := &pb.RelationTip{Actor: &pb.OperationUser{Uid: 10, DisplayName: "张三"}}
	if operation != pb.MsgOperation_MSG_OPERATION_GROUP_MEMBER_JOINED {
		data.Members = []*pb.OperationUser{{Uid: 20, DisplayName: "李四"}}
	}
	body, err := sonic.MarshalString(&pb.OperationTipMsg{Operation: operation, OperatorUid: 10, RelationTip: data})
	if err != nil {
		t.Fatal(err)
	}
	return &mq.MQMessage{MsgId: "0:send:" + id, MemberVer: 3, Msg: &pb.Message{ConvId: 9, ConvType: convType, Source: pb.MsgSource_MSG_SOURCE_SYSTEM, MsgType: pb.MsgType_MSG_TYPE_OPERATION_TIP, CliMsgId: &id, Body: []byte(body)}}
}
func TestRelationTipCommandAndNotification(t *testing.T) {
	for _, test := range []struct {
		operation pb.MsgOperation
		convType  uint32
	}{{pb.MsgOperation_MSG_OPERATION_FRIEND_ESTABLISHED, 1}, {pb.MsgOperation_MSG_OPERATION_GROUP_MEMBER_INVITED, 2}, {pb.MsgOperation_MSG_OPERATION_GROUP_MEMBER_JOINED, 2}} {
		envelope := relationEnvelope(t, test.operation, test.convType)
		command, err := DecodeCommand(envelope)
		if err != nil {
			t.Fatal(err)
		}
		if !command.SystemTip || command.GetSend().Uid != 0 || command.MemberVer != 3 || command.GetSend().Body != string(envelope.Msg.Body) {
			t.Fatalf("lost system event: %v", command)
		}
		message := proto.Clone(envelope.Msg).(*pb.Message)
		message.CliMsgId = nil
		message.MsgSeq = 7
		notice, err := Notification(&mq.MsgNotification{Operation: OperationType("send"), EventId: 123, MemberVer: 3}, message)
		if err != nil || !proto.Equal(notice.GetMsg(), message) {
			t.Fatalf("notification wrapped or changed persisted tip: %v %v", notice, err)
		}
	}
}
func TestRelationTipRejectsInvalidIdentityAndScope(t *testing.T) {
	for name, mutate := range map[string]func(*mq.MQMessage){
		"user source":        func(m *mq.MQMessage) { m.Msg.Source = pb.MsgSource_MSG_SOURCE_USER; m.Msg.SenderUid = 10 },
		"actor sender":       func(m *mq.MQMessage) { m.Msg.SenderUid = 10 },
		"wrong id":           func(m *mq.MQMessage) { m.MsgId = "10:send:" + m.Msg.GetCliMsgId() },
		"target override":    func(m *mq.MQMessage) { m.TargetUids = []int64{10} },
		"no version":         func(m *mq.MQMessage) { m.MemberVer = 0 },
		"wrong conversation": func(m *mq.MQMessage) { m.Msg.ConvType = 1 },
		"missing data":       func(m *mq.MQMessage) { m.Msg.Body = []byte(`{"operation":10}`) },
		"unknown operation": func(m *mq.MQMessage) {
			m.Msg.Body = []byte(`{"operation":8,"operator_uid":"10","relation_tip":{"actor":{"uid":"10"}}}`)
		},
		"duplicate actor": func(m *mq.MQMessage) {
			m.Msg.Body = []byte(`{"operation":10,"operator_uid":"10","relation_tip":{"actor":{"uid":"10"},"members":[{"uid":"10"}]}}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := relationEnvelope(t, pb.MsgOperation_MSG_OPERATION_GROUP_MEMBER_INVITED, 2)
			mutate(m)
			if _, err := DecodeCommand(m); err == nil {
				t.Fatal("accepted invalid relation event")
			}
		})
	}
}
