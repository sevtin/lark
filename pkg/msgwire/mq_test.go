package msgwire

import (
	"testing"

	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"lark/pkg/msgpolicy"

	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func TestCommandEnvelopeRoundTrip(t *testing.T) {
	uuid := "550e8400-e29b-41d4-a716-446655440000"
	commands := []*mq.MsgCommand{
		{Operation: &mq.MsgCommand_Send{Send: &pb.SendReq{Uid: 42, ConvId: 8, CliMsgId: uuid, MsgType: pb.MsgType_MSG_TYPE_TEXT, Body: `{"content":"hello"}`, VisibleUids: []uint64{42, 43}}}},
		{Operation: &mq.MsgCommand_MarkRead{MarkRead: &pb.MarkReadReq{Uid: 42, ConvId: 8, ReadSeq: 3, RequestUuid: uuid}}},
		{Operation: &mq.MsgCommand_Recall{Recall: &pb.RecallReq{Uid: 42, ConvId: 8, MsgSeq: 3, RequestUuid: uuid}}},
		{Operation: &mq.MsgCommand_Update{Update: &pb.UpdateReq{Uid: 42, ConvId: 8, MsgSeq: 3, RequestUuid: uuid, Body: `{"content":"new"}`, ExpectedChangeSeq: 7}}},
		{Operation: &mq.MsgCommand_Delete{Delete: &pb.DeleteReq{Uid: 42, ConvId: 8, MsgSeq: 3, RequestUuid: uuid}}},
		{Operation: &mq.MsgCommand_Pin{Pin: &pb.PinReq{Uid: 42, ConvId: 8, MsgSeq: 3, RequestUuid: uuid}}},
		{Operation: &mq.MsgCommand_Unpin{Unpin: &pb.UnpinReq{Uid: 42, ConvId: 8, MsgSeq: 3, RequestUuid: uuid}}},
		{Operation: &mq.MsgCommand_Forward{Forward: &pb.ForwardReq{Uid: 42, ConvId: 8, CliMsgId: uuid, Items: []*pb.ForwardItem{{ConvId: 9, SrvMsgId: 4}}, Title: "forward"}}},
	}
	for _, command := range commands {
		command.ConvType = 1
		req, _, _ := msgpolicy.RequestOf(command)
		req.ProtoReflect().Set(req.ProtoReflect().Descriptor().Fields().ByName("conv_type"), protoreflect.ValueOfUint32(1))
		command.ReceiverUid = 43
		command.MemberVer = 19
		command.SenderName = "测试昵称"
		command.SenderAvatar = "avatar.png"
		envelope, err := Command(command)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := DecodeCommand(envelope)
		if err != nil {
			t.Fatal(err)
		}
		if !proto.Equal(command, decoded) {
			t.Fatalf("roundtrip mismatch: %v / %v", command, decoded)
		}
		envelope.MsgId = "tampered"
		if _, err := DecodeCommand(envelope); err == nil {
			t.Fatal("accepted mismatched idempotency identity")
		}
	}
	if mq.File_pkg_proto_pb_mq_mq_proto.Messages().Get(0).Fields().Len() != 6 {
		t.Fatal("MQ envelope must contain six fields including member_ver and expected_server_epoch")
	}
}
func TestNotificationScopeAndOperationEnum(t *testing.T) {
	notice := &mq.MsgNotification{EventId: 3, ConvId: 8, Operation: OperationType("update"), ActorUid: 42, MsgSeq: 2, EventSeq: 4, VisibilityScope: 1}
	if _, err := Notification(notice, nil); err == nil {
		t.Fatal("restricted message cannot fall back to all members")
	}
	notice.VisibleUids = []uint64{42, 43}
	envelope, err := Notification(notice, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(envelope.TargetUids) != 2 {
		t.Fatal("lost whitelist")
	}
	tip := new(pb.OperationTipMsg)
	if err := sonic.Unmarshal(envelope.Msg.Body, tip); err != nil {
		t.Fatal(err)
	}
	if tip.Operation != pb.MsgOperation_MSG_OPERATION_UPDATE || tip.EventSeq != 4 {
		t.Fatal(tip)
	}
	notice.Uid = 42
	envelope, err = Notification(notice, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(envelope.TargetUids) != 1 || envelope.TargetUids[0] != 42 {
		t.Fatal("private result leaked to conversation recipients")
	}
}

func TestNotificationPersistsMemberVersionThroughOutbox(t *testing.T) {
	for _, operation := range []string{"send", "forward", "update", "recall", "pin", "unpin", "mark_read", "delete"} {
		t.Run(operation, func(t *testing.T) {
			original := &mq.MsgNotification{EventId: 3, ConvId: 8, Operation: OperationType(operation), MemberVer: 27}
			// outbox persists metadata as Sonic JSON before the independent dispatcher loads it.
			payload, err := sonic.Marshal(original)
			if err != nil {
				t.Fatal(err)
			}
			restored := new(mq.MsgNotification)
			if err := sonic.Unmarshal(payload, restored); err != nil {
				t.Fatal(err)
			}
			envelope, err := Notification(restored, &pb.Message{ConvId: 8, ConvType: 2, SenderUid: 42})
			if err != nil {
				t.Fatal(err)
			}
			wire, err := proto.Marshal(envelope)
			if err != nil {
				t.Fatal(err)
			}
			decoded := new(mq.MQMessage)
			if err := proto.Unmarshal(wire, decoded); err != nil {
				t.Fatal(err)
			}
			if decoded.MemberVer != 27 {
				t.Fatalf("member version lost: %d", decoded.MemberVer)
			}
		})
	}
}

func TestUnknownVisibilityCannotBecomePublic(t *testing.T) {
	const unknownScope = 2
	cmd := &mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_Send{Send: &pb.SendReq{
		Uid: 42, ConvType: 2, ConvId: 8, CliMsgId: "550e8400-e29b-41d4-a716-446655440000", MsgType: pb.MsgType_MSG_TYPE_TEXT,
	}}}
	frame, err := Command(cmd)
	if err != nil {
		t.Fatal(err)
	}
	frame.Msg.VisibilityScope = unknownScope
	if _, err := DecodeCommand(frame); err == nil {
		t.Fatal("unknown scope decoded as public send")
	}
	if _, err := Notification(&mq.MsgNotification{VisibilityScope: unknownScope, Operation: OperationType("update")}, nil); err == nil {
		t.Fatal("unknown scope published as public update")
	}
}

func TestNotificationRejectsInvalidOperationAndMissingBody(t *testing.T) {
	for _, operation := range []pb.MsgOperation{pb.MsgOperation_MSG_OPERATION_UNSPECIFIED, pb.MsgOperation_MSG_OPERATION_FRIEND_ESTABLISHED, pb.MsgOperation(999)} {
		if _, err := Notification(&mq.MsgNotification{Operation: operation}, nil); err == nil {
			t.Fatalf("accepted unsupported operation %v", operation)
		}
	}
	for _, operation := range []pb.MsgOperation{pb.MsgOperation_MSG_OPERATION_SEND, pb.MsgOperation_MSG_OPERATION_FORWARD} {
		if _, err := Notification(&mq.MsgNotification{Operation: operation}, nil); err == nil {
			t.Fatal("successful send requires its committed message")
		}
		if _, err := Notification(&mq.MsgNotification{Operation: operation, Uid: 42, Code: 2409}, nil); err != nil {
			t.Fatal(err)
		}
	}
}
