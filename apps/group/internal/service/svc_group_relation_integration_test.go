package service

import (
	"context"
	"errors"
	"testing"

	"github.com/bytedance/sonic"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"

	"lark/apps/internal/socialtest"
	"lark/apps/msg_store/testutil"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	"lark/pkg/eventwire"
	"lark/pkg/msgwire"
	pb "lark/pkg/proto/pb_group"
	historypb "lark/pkg/proto/pb_history"
	mq "lark/pkg/proto/pb_mq"
	msgpb "lark/pkg/proto/pb_msg"
	userpb "lark/pkg/proto/pb_user"
	"lark/pkg/relationtip"
	"lark/pkg/utils"
)

type relationUsers struct{ userpb.UserServiceClient }

func (relationUsers) Exists(context.Context, *userpb.ExistsReq, ...grpc.CallOption) (*userpb.ExistsResp, error) {
	return &userpb.ExistsResp{Data: &userpb.ExistsData{AllExist: true}}, nil
}

type relationHistory struct {
	historypb.MessageQueryServiceClient
	db *gorm.DB
}

func (h relationHistory) MessageHead(ctx context.Context, req *historypb.MessageHeadReq, _ ...grpc.CallOption) (*historypb.MessageHeadResp, error) {
	seq, err := repo.NewMessageCommitHeadRepository(h.db).CommittedSeq(ctx, req.ConvId)
	return &historypb.MessageHeadResp{Data: &historypb.MessageHeadData{MsgSeq: seq}}, err
}

type relationPublisher struct {
	apply  func(*mq.MQMessage) error
	events []*mq.MQMessage
	fail   bool
}

func (p *relationPublisher) EnQueueTopic(topic string, m proto.Message, _ string) (int32, int64, error) {
	if topic == constant.KafkaTopicEvent {
		return 0, 0, nil
	}
	envelope := proto.Clone(m).(*mq.MQMessage)
	p.events = append(p.events, envelope)
	if p.fail {
		return 0, 0, errors.New("broker unavailable")
	}
	return 0, 0, p.apply(envelope)
}
func TestRelationGroupJoinsAndPartialInvitations(t *testing.T) {
	chat, messages := socialtest.Databases(t)
	if err := xsnowflake.NewSnowflake(32); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, uid := range []int64{10, 20, 30, 40, 50} {
		if err := chat.Create(&po.UserProfile{UID: uid, Nickname: "name"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	store := testutil.NewStore(messages)
	publisher := &relationPublisher{apply: func(envelope *mq.MQMessage) error {
		var tip msgpb.OperationTipMsg
		if err := sonic.Unmarshal(envelope.Msg.Body, &tip); err != nil {
			t.Fatal(err)
		}
		targets := []uint64{tip.RelationTip.Actor.Uid}
		if tip.Operation == msgpb.MsgOperation_MSG_OPERATION_GROUP_MEMBER_INVITED {
			targets = nil
			for _, member := range tip.RelationTip.Members {
				targets = append(targets, member.Uid)
			}
		}
		var committed int64
		if err := chat.Model(&po.ConversationMember{}).Where("conv_id=? AND member_uid IN ? AND member_status=0", envelope.Msg.ConvId, targets).Count(&committed).Error; err != nil {
			t.Fatal(err)
		}
		if committed != int64(len(targets)) {
			t.Fatal("message sent before membership commit")
		}
		command, err := msgwire.DecodeCommand(envelope)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := store.Apply(ctx, command); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}}
	s := &groupService{events: eventwire.NewSender(publisher), db: chat, nowMillis: func() int64 { return 1000 }, conversations: repo.NewConversationRepository(chat), members: repo.NewConversationMemberRepository(chat), configs: repo.NewGroupConfigRepository(chat), requests: repo.NewGroupRequestRepository(chat), states: repo.NewUserListStateRepository(chat), personal: repo.NewUserConversationRepository(chat), syncPending: repo.NewConversationSyncPendingRepository(chat), memberBatches: repo.NewGroupMemberBatchRepository(chat), users: relationUsers{}, history: relationHistory{db: messages}, relationTips: relationtip.NewSender(repo.NewUserProfileRepository(chat), publisher)}
	created, err := s.create(ctx, &pb.CreateReq{Uid: 10, ConvName: "test"})
	if err != nil || created.Code != 0 {
		t.Fatalf("create: %v %v", created, err)
	}
	convID := created.Data.Conversation.ConvId
	if err := store.Apply(ctx, &mq.MsgCommand{ConvType: 2, MemberVer: 1, Operation: &mq.MsgCommand_Send{Send: &msgpb.SendReq{Uid: 10, ConvId: convID, ConvType: 2, MsgType: msgpb.MsgType_MSG_TYPE_TEXT, Body: `{"content":"before join"}`, CliMsgId: utils.NewUUID()}}}); err != nil {
		t.Fatal(err)
	}
	pending, err := s.sendRequest(ctx, &pb.SendRequestReq{Uid: 20, ConvId: convID})
	if err != nil || pending.Code != 0 {
		t.Fatalf("apply: %v %v", pending, err)
	}
	if len(publisher.events) != 0 {
		t.Fatal("application created premature tip")
	}
	accepted, err := s.acceptRequest(ctx, &pb.AcceptRequestReq{Uid: 10, ConvId: convID, RequestId: pending.Data.RequestId})
	if err != nil || accepted.Code != 0 {
		t.Fatalf("approve: %v %v", accepted, err)
	}
	if err := chat.Model(&po.GroupConfig{}).Where("conv_id=?", convID).Update("join_policy", constant.GroupJoinPolicyOpen).Error; err != nil {
		t.Fatal(err)
	}
	joined, err := s.sendRequest(ctx, &pb.SendRequestReq{Uid: 30, ConvId: convID})
	if err != nil || joined.Code != 0 {
		t.Fatalf("direct join: %v %v", joined, err)
	}
	invited, err := s.addMember(ctx, &pb.AddMemberReq{Uid: 10, ConvId: convID, MemberUids: []uint64{20, 40, 50}})
	if err != nil || invited.Code != 0 {
		t.Fatalf("invite: %v %v", invited, err)
	}
	// A newer removal prevents an older invite task from adding this target.
	if err := chat.Create(&po.ConversationMember{ConvId: convID, MemberUid: 50, MemberStatus: constant.ConversationMemberLeft, MemberVer: 999}).Error; err != nil {
		t.Fatal(err)
	}
	var batch po.GroupMemberBatch
	if err := chat.Where("task_id=?", invited.Data.TaskId).Take(&batch).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.applyMemberBatch(ctx, batch.BatchId); err != nil {
		t.Fatal(err)
	}
	if err := s.applyMemberBatch(ctx, batch.BatchId); err != nil {
		t.Fatal(err)
	}
	events := publisher.events
	if len(events) != 3 {
		t.Fatalf("expected two joins and one successful invitation, got %d", len(events))
	}
	for _, row := range events {
		envelope := row
		var tip msgpb.OperationTipMsg
		sonic.Unmarshal(envelope.Msg.Body, &tip)
		if tip.Operation == msgpb.MsgOperation_MSG_OPERATION_GROUP_MEMBER_INVITED {
			if tip.RelationTip.Actor.Uid != 10 || len(tip.RelationTip.Members) != 1 || tip.RelationTip.Members[0].Uid != 40 {
				t.Fatalf("invitation included skipped members: %v", &tip)
			}
		} else if tip.RelationTip.Actor.Uid == 10 {
			t.Fatal("approval actor incorrectly became joiner")
		}
	}
	var tips []po.Message
	if err := messages.Where("msg_type=11").Find(&tips).Error; err != nil {
		t.Fatal(err)
	}
	if len(tips) != 3 {
		t.Fatalf("duplicate consumption created %d tips", len(tips))
	}
	for _, m := range tips {
		if m.UnreadMode != 0 || m.SenderUid != 0 {
			t.Fatal("system message counted or attributed to user")
		}
		var body msgpb.OperationTipMsg
		sonic.UnmarshalString(m.Body, &body)
		uid := body.RelationTip.Actor.Uid
		if body.Operation == msgpb.MsgOperation_MSG_OPERATION_GROUP_MEMBER_INVITED {
			uid = 40
		}
		member, err := s.members.Get(ctx, convID, uid)
		if err != nil {
			t.Fatal(err)
		}
		if m.MsgSeq < member.MinVisibleSeq {
			t.Fatalf("joining user cannot see own tip: seq=%d min=%d", m.MsgSeq, member.MinVisibleSeq)
		}
	}
	var head po.MessageCommitHead
	messages.Where("conv_id=?", convID).Take(&head)
	if head.TotalMsgCount != 1 {
		t.Fatalf("tips changed unread total: %d", head.TotalMsgCount)
	}
	// Publishing is best effort: one failed send cannot roll back a committed member.
	publisher.fail = true
	joinedDespiteFailure, err := s.sendRequest(ctx, &pb.SendRequestReq{Uid: 60, ConvId: convID})
	if err != nil || joinedDespiteFailure.Code != 0 {
		t.Fatalf("send failure changed join outcome: %v %v", joinedDespiteFailure, err)
	}
	member, err := s.members.Get(ctx, convID, 60)
	if err != nil || member.MemberUid != 60 || len(publisher.events) != 4 {
		t.Fatalf("membership not committed before one failed send: %v %v", member, err)
	}
}
