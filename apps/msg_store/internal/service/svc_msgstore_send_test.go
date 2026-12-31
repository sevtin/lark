package service

import (
	"slices"
	"testing"

	"github.com/bytedance/sonic"

	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	pb "lark/pkg/proto/pb_msg"
)

func TestPrepareSendRecipientsPreservesRequest(t *testing.T) {
	body, err := sonic.MarshalString(&pb.AtMsg{Mentions: []*pb.Mention{{Uid: 15}, {Uid: 7}, {Uid: 15}}})
	if err != nil {
		t.Fatal(err)
	}
	req := &pb.SendReq{
		Uid: 9, MsgType: pb.MsgType_MSG_TYPE_MENTION_TEXT, Body: body,
		VisibleUids: []uint64{15, 7, 15},
	}
	before, err := msgpolicy.RequestHash(req)
	if err != nil {
		t.Fatal(err)
	}
	got := prepareSendRecipients(req, constant.ConversationTypeGroup)
	if !slices.Equal(got.audience, []uint64{7, 9, 15}) {
		t.Fatalf("group recipients: %v, %v", got, err)
	}
	private := prepareSendRecipients(req, constant.ConversationTypePrivate)
	if len(private.audience) != 0 {
		t.Fatalf("private recipients: %v, %v", private, err)
	}
	after, err := msgpolicy.RequestHash(req)
	if err != nil || before != after || !slices.Equal(req.VisibleUids, []uint64{15, 7, 15}) {
		t.Fatal("recipient preparation changed the idempotency input")
	}
	req.VisibleUids = nil
	public := prepareSendRecipients(req, constant.ConversationTypeGroup)
	if len(public.audience) != 0 {
		t.Fatalf("public mention changed visibility: %v, %v", public, err)
	}
}
