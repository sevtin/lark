package service

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"

	group_client "lark/apps/group/client"
	"lark/domain/po"
	"lark/domain/repo"
	dto "lark/pkg/proto/dto_msg"
	"lark/pkg/proto/dto_user"
	conv "lark/pkg/proto/pb_group"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
	user "lark/pkg/proto/pb_user"
)

type accessClient struct {
	group_client.GroupClient
	deny            bool
	role            *uint32
	allowMentionAll bool
}

func (c accessClient) Access(_ context.Context, req *conv.AccessReq, _ ...grpc.CallOption) (*conv.AccessResp, error) {
	if c.deny {
		return &conv.AccessResp{Code: 2703, Msg: "denied"}, nil
	}
	role := uint32(2)
	if c.role != nil {
		role = *c.role
	}
	return &conv.AccessResp{Data: &dto.Access{ConvId: 9, MemberVer: 27, ConvType: 2, Role: role, MemberUid: 42, Alias: "测试昵称", CanMentionAll: req.IncludeMentionAll && (role > 0 || c.allowMentionAll)}}, nil
}

type missingReceipt struct {
	repo.MessageRequestReceiptRepository
}

func (missingReceipt) Get(context.Context, uint64, string, string) (*po.MessageRequestReceipt, error) {
	return nil, gorm.ErrRecordNotFound
}

type publisher struct {
	called   int
	err      error
	envelope *mq.MQMessage
	key      string
}

func (p *publisher) EnQueue(m proto.Message, key string) (int32, int64, error) {
	p.called++
	p.envelope = m.(*mq.MQMessage)
	p.key = key
	return 0, 0, p.err
}
func TestSendSuccessRequiresKafkaConfirmation(t *testing.T) {
	request := &pb.SendReq{Uid: 42, ConvId: 9, ConvType: 2, CliMsgId: "550e8400-e29b-41d4-a716-446655440000", MsgType: pb.MsgType_MSG_TYPE_TEXT, Body: `{"content":"hello"}`}
	producer := &publisher{err: errors.New("broker failed")}
	s := NewMsgService(ReadDependencies{User: senderClient{}, State: commandEpoch{}, Group: accessClient{}, Receipts: missingReceipt{}}, producer)
	if resp, err := s.Send(context.Background(), request); err == nil || resp != nil {
		t.Fatal("acknowledged failed Kafka publish")
	}
	producer.err = nil
	resp, err := s.Send(context.Background(), request)
	if err != nil || !resp.Data.Accepted || producer.key != "9" {
		t.Fatalf("%v %v", resp, err)
	}
	if producer.envelope.MemberVer != 27 {
		t.Fatal("MQ lost trusted conversation member version")
	}
	if string(producer.envelope.Msg.Body) != request.Body || producer.envelope.Msg.MsgType != request.MsgType || producer.envelope.Msg.ConvType != 2 || producer.envelope.Msg.SenderName != "测试昵称" || producer.envelope.Msg.SenderAvatar != "avatar.png" {
		t.Fatal("ordinary send must carry actual Message")
	}
	s = NewMsgService(ReadDependencies{User: senderClient{}, State: commandEpoch{}, Group: accessClient{deny: true}, Receipts: missingReceipt{}}, producer)
	before := producer.called
	resp, err = s.Send(context.Background(), request)
	if err != nil || resp.Code == 0 || producer.called != before {
		t.Fatal("published unauthorized send")
	}
}

func TestPrivateSendRejectsVisibilitySettings(t *testing.T) {
	s := &msgService{}
	req := &pb.SendReq{Uid: 42, ConvId: 9, ConvType: 1, CliMsgId: "550e8400-e29b-41d4-a716-446655440000", MsgType: pb.MsgType_MSG_TYPE_TEXT, Body: `{"content":"hello"}`, VisibleUids: []uint64{42}}
	resp, err := s.Send(t.Context(), req)
	if err != nil || resp.Code == 0 {
		t.Fatalf("private visibility accepted: %v %v", resp, err)
	}
}

func TestGroupMemberCanMentionAll(t *testing.T) {
	memberRole := uint32(0)
	producer := new(publisher)
	s := NewMsgService(ReadDependencies{
		User: senderClient{}, State: commandEpoch{},
		Group: accessClient{role: &memberRole, allowMentionAll: true}, Receipts: missingReceipt{},
	}, producer)
	req := &pb.SendReq{
		Uid: 42, ConvId: 9, ConvType: 2,
		CliMsgId: "550e8400-e29b-41d4-a716-446655440000",
		MsgType:  pb.MsgType_MSG_TYPE_MENTION_TEXT,
		Body:     `{"content":"@all","mentions":[{"uid":"0","offset":0,"length":4}]}`,
	}
	resp, err := s.Send(t.Context(), req)
	if err != nil || !resp.GetData().GetAccepted() || producer.called != 1 {
		t.Fatalf("ordinary group member @all rejected: response=%v err=%v", resp, err)
	}
	denied := NewMsgService(ReadDependencies{
		User: senderClient{}, State: commandEpoch{},
		Group: accessClient{role: &memberRole}, Receipts: missingReceipt{},
	}, producer)
	resp, err = denied.Send(t.Context(), req)
	if err != nil || resp.GetCode() == 0 || producer.called != 1 {
		t.Fatalf("disabled member @all accepted: response=%v err=%v", resp, err)
	}
}

type targetAccess struct {
	accessClient
	version uint64
	members []*dto.Member
}

func (c *targetAccess) Access(ctx context.Context, r *conv.AccessReq, opts ...grpc.CallOption) (*conv.AccessResp, error) {
	resp, err := c.accessClient.Access(ctx, r, opts...)
	resp.Data.MemberVer = c.version
	return resp, err
}

func (c *targetAccess) ValidateMembers(context.Context, *conv.ValidateMembersReq, ...grpc.CallOption) (*conv.ValidateMembersResp, error) {
	c.version++
	return &conv.ValidateMembersResp{Data: c.members}, nil
}

func TestSendUsesValidatedAudienceAndMemberVersion(t *testing.T) {
	client := &targetAccess{version: 27, members: []*dto.Member{{MemberUid: 43}}}
	producer := new(publisher)
	s := NewMsgService(ReadDependencies{User: senderClient{}, State: commandEpoch{}, Group: client, Receipts: missingReceipt{}}, producer)
	req := &pb.SendReq{Uid: 42, ConvId: 9, ConvType: 2, CliMsgId: "550e8400-e29b-41d4-a716-446655440000", MsgType: pb.MsgType_MSG_TYPE_TEXT, Body: `{"content":"hello"}`, VisibleUids: []uint64{43}}
	r, err := s.Send(t.Context(), req)
	if err != nil || !r.GetData().GetAccepted() || producer.envelope.GetMemberVer() != client.version {
		t.Errorf("stale member snapshot: %v %v %v", producer.envelope, r, err)
	}
	client.members = []*dto.Member{{MemberUid: 44}}
	r, err = s.Send(t.Context(), req)
	if err != nil || r.GetCode() == 0 || producer.called != 1 {
		t.Fatalf("wrong target accepted: %v %v", r, err)
	}
}

type commandEpoch struct{ repo.ServiceStateRepository }

func (commandEpoch) Epoch(context.Context) (string, error) { return "", nil }

type senderClient struct {
	user.UserServiceClient
	wrongUID bool
	err      error
}

func (c senderClient) SenderDisplay(ctx context.Context, req *user.SenderDisplayReq, opts ...grpc.CallOption) (*user.SenderDisplayResp, error) {
	if c.err != nil {
		return nil, c.err
	}
	uid := req.Uid
	if c.wrongUID {
		uid++
	}
	return &user.SenderDisplayResp{Data: &dto_user.UserDisplay{Uid: uid, Nickname: "昵称", AvatarSmall: "avatar.png"}}, nil
}

func TestSenderSnapshotPrecedence(t *testing.T) {
	profile := &dto_user.UserDisplay{Uid: 42, Nickname: "昵称", AvatarSmall: "avatar.png"}
	for _, tc := range []struct {
		kind                uint32
		remark, alias, want string
	}{
		{1, "好友备注", "ignored", "好友备注"},
		{1, "", "ignored", "昵称"},
		{2, "ignored", "群昵称", "群昵称"},
		{2, "ignored", "  ", "昵称"},
		{3, "", "频道昵称", "频道昵称"},
	} {
		command := senderCommand(&dto.Access{ConvType: tc.kind, MemberUid: 42, ReceiverRemark: tc.remark, Alias: tc.alias}, profile)
		if command.SenderName != tc.want || command.SenderAvatar != profile.AvatarSmall {
			t.Fatalf("%+v: %v", tc, command)
		}
	}
}

func TestSendRejectsInvalidSenderDisplay(t *testing.T) {
	for _, client := range []senderClient{{wrongUID: true}, {err: errors.New("user unavailable")}} {
		producer := new(publisher)
		s := NewMsgService(ReadDependencies{User: client, State: commandEpoch{}, Group: accessClient{}, Receipts: missingReceipt{}}, producer)
		req := &pb.SendReq{Uid: 42, ConvId: 9, ConvType: 2, CliMsgId: "550e8400-e29b-41d4-a716-446655440000", MsgType: pb.MsgType_MSG_TYPE_TEXT, Body: `{"content":"hello"}`}
		if resp, err := s.Send(t.Context(), req); err == nil || resp != nil || producer.called != 0 {
			t.Fatalf("invalid sender accepted: %v %v", resp, err)
		}
	}
}
