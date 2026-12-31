package service

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/bytedance/sonic"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	"lark/apps/internal/socialtest"
	"lark/apps/msg_store/testutil"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	"lark/pkg/eventwire"
	"lark/pkg/msgwire"
	userdto "lark/pkg/proto/dto_user"
	pb "lark/pkg/proto/pb_friend"
	mq "lark/pkg/proto/pb_mq"
	msgpb "lark/pkg/proto/pb_msg"
	userpb "lark/pkg/proto/pb_user"
	"lark/pkg/relationtip"
)

type relationUsers struct {
	userpb.UserServiceClient
	policy uint32
}

func (u relationUsers) Exists(context.Context, *userpb.ExistsReq, ...grpc.CallOption) (*userpb.ExistsResp, error) {
	return &userpb.ExistsResp{Data: &userpb.ExistsData{AllExist: true}}, nil
}

func (u relationUsers) Detail(context.Context, *userpb.DetailReq, ...grpc.CallOption) (*userpb.DetailResp, error) {
	return &userpb.DetailResp{}, nil
}
func (u relationUsers) Config(context.Context, *userpb.ConfigReq, ...grpc.CallOption) (*userpb.ConfigResp, error) {
	return &userpb.ConfigResp{Data: &userdto.UserConfig{FriendPolicy: u.policy}}, nil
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
func TestRelationFriendshipTransactionAndMessage(t *testing.T) {
	chat, messages := socialtest.Databases(t)
	if err := xsnowflake.NewSnowflake(31); err != nil {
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
		var committed int64
		if err := chat.Model(&po.Friend{}).Where("uid=? AND friend_uid=? AND deleted_ts=0", tip.RelationTip.Actor.Uid, tip.RelationTip.Members[0].Uid).Count(&committed).Error; err != nil {
			t.Fatal(err)
		}
		if committed != 1 {
			t.Fatal("message sent before friendship commit")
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
	s := &friendService{
		events: eventwire.NewSender(publisher), db: chat, nowMillis: func() int64 { return 1000 },
		conversations: repo.NewConversationRepository(chat), members: repo.NewConversationMemberRepository(chat),
		friends: repo.NewFriendRepository(chat), requests: repo.NewFriendRequestRepository(chat), blocks: repo.NewUserBlockRepository(chat),
		states: repo.NewUserListStateRepository(chat), personal: repo.NewUserConversationRepository(chat),
		syncPending: repo.NewConversationSyncPendingRepository(chat), users: relationUsers{policy: constant.FriendPolicyAllow},
		relationTips: relationtip.NewSender(repo.NewUserProfileRepository(chat), publisher),
	}
	direct, err := s.sendRequest(ctx, &pb.SendRequestReq{Uid: 10, TargetUid: 20})
	if err != nil || direct.Code != 0 {
		t.Fatalf("direct: %v %v", direct, err)
	}
	original, err := s.friends.GetTx(ctx, chat, 10, 20)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.sendRequest(ctx, &pb.SendRequestReq{Uid: 10, TargetUid: 20})
	if err != nil || again.Code != constant.FRIEND_RESULT_CONFLICT || len(publisher.events) != 1 {
		t.Fatalf("duplicate: %v %v", again, err)
	}
	deleted, err := s.delete(ctx, &pb.DeleteReq{Uid: 10, TargetUid: 20})
	if err != nil || deleted.Code != 0 {
		t.Fatalf("delete: %v %v", deleted, err)
	}
	// 模拟旧库单向删除后的个人投影滞后。清空和入群边界分别取更严格的一侧。
	if err := chat.Exec("UPDATE conversation_member SET clear_seq=7 WHERE conv_id=? AND member_uid=10", original.ConvId).Error; err != nil {
		t.Fatal(err)
	}
	if err := chat.Exec("UPDATE user_conversation SET min_visible_seq=4,pinned_order=8 WHERE conv_id=? AND uid=10", original.ConvId).Error; err != nil {
		t.Fatal(err)
	}
	audit, err := os.ReadFile("../../../../scripts/mysql/examples/check_list_membership.sql")
	if err != nil {
		t.Fatal(err)
	}
	var mismatches []struct{ Uid, ConvId uint64 }
	if err := chat.Raw(string(audit)).Scan(&mismatches).Error; err != nil || len(mismatches) != 1 || mismatches[0].Uid != 10 || mismatches[0].ConvId != original.ConvId {
		t.Fatalf("removed private projection escaped audit: %v %v", mismatches, err)
	}
	before, err := s.personal.Get(ctx, 10, original.ConvId)
	if err != nil || before.RemovedTs == 0 {
		t.Fatalf("missing tombstone: %v %v", before, err)
	}
	restored, err := s.sendRequest(ctx, &pb.SendRequestReq{Uid: 20, TargetUid: 10})
	if err != nil || restored.Code != 0 {
		t.Fatalf("restore existing private: %v %v", restored, err)
	}
	after, err := s.personal.Get(ctx, 10, original.ConvId)
	if err != nil || after.RemovedTs != 0 || after.ClearSeq != 7 || after.MinVisibleSeq != 4 || after.PinnedOrder != 8 || after.StateVer <= before.StateVer {
		t.Fatalf("incorrect restored projection: %v %v", after, err)
	}
	mismatches = nil
	if err := chat.Raw(string(audit)).Scan(&mismatches).Error; err != nil || len(mismatches) != 0 {
		t.Fatalf("remaining mismatches: %v %v", mismatches, err)
	}
	current, err := s.friends.GetTx(ctx, chat, 10, 20)
	if err != nil || current.ConvId != original.ConvId || len(publisher.events) != 2 || publisher.events[1].MemberVer == 0 {
		t.Fatalf("private not reused or version missing: %v %v", current, err)
	}
	s.users = relationUsers{policy: constant.FriendPolicyApproval}
	pending, err := s.sendRequest(ctx, &pb.SendRequestReq{Uid: 30, TargetUid: 40})
	if err != nil || pending.Code != 0 {
		t.Fatalf("pending: %v %v", pending, err)
	}
	if len(publisher.events) != 2 {
		t.Fatal("pending request sent a tip")
	}
	accepted, err := s.acceptRequest(ctx, &pb.AcceptRequestReq{Uid: 40, RequestId: pending.Data.RequestId})
	if err != nil || accepted.Code != 0 {
		t.Fatalf("accept: %v %v", accepted, err)
	}
	s.users = relationUsers{policy: constant.FriendPolicyAllow}
	var workers sync.WaitGroup
	gate := make(chan struct{})
	results := make(chan error, 8)
	for range 8 {
		workers.Go(func() {
			<-gate
			_, err := s.sendRequest(ctx, &pb.SendRequestReq{Uid: 10, TargetUid: 50})
			results <- err
		})
	}
	close(gate)
	workers.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Errorf("concurrent friendship: %v", err)
		}
	}
	if len(publisher.events) != 4 {
		t.Fatalf("concurrent duplicate events: %d", len(publisher.events))
	}
	var rows []po.Message
	if err := messages.Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 {
		t.Fatalf("duplicate delivery created %d messages", len(rows))
	}
	for _, m := range rows {
		var tip msgpb.OperationTipMsg
		if err := sonic.UnmarshalString(m.Body, &tip); err != nil {
			t.Fatal(err)
		}
		if tip.Operation != msgpb.MsgOperation_MSG_OPERATION_FRIEND_ESTABLISHED || m.SenderUid != 0 || m.UnreadMode != 0 || m.CliMsgId != nil {
			t.Fatalf("invalid persisted tip: %v", m)
		}
	}
	var heads []po.MessageCommitHead
	messages.Find(&heads)
	for _, head := range heads {
		if head.TotalMsgCount != 0 {
			t.Fatal("system tip increased unread count")
		}
	}
	publisher.fail = true
	failedSend, err := s.sendRequest(ctx, &pb.SendRequestReq{Uid: 10, TargetUid: 30})
	if err != nil || failedSend.Code != 0 {
		t.Fatalf("send failure changed friendship outcome: %v %v", failedSend, err)
	}
	relation, err := s.friends.GetTx(ctx, chat, 10, 30)
	if err != nil || relation.DeletedTs != 0 || relation.ConvId == 0 || len(publisher.events) != 5 {
		t.Fatalf("friendship not committed before one failed send: %v %v", relation, err)
	}
}

func TestRelationPrivateProjectionRecovery(t *testing.T) {
	if err := xsnowflake.NewSnowflake(31); err != nil {
		t.Fatal(err)
	}
	chat, _ := socialtest.Databases(t)
	ctx := t.Context()
	s := &friendService{
		db: chat, nowMillis: func() int64 { return 1234 },
		conversations: repo.NewConversationRepository(chat), members: repo.NewConversationMemberRepository(chat),
		states: repo.NewUserListStateRepository(chat), friends: repo.NewFriendRepository(chat), blocks: repo.NewUserBlockRepository(chat),
		personal: repo.NewUserConversationRepository(chat), syncPending: repo.NewConversationSyncPendingRepository(chat),
	}
	if err := chat.Exec(`INSERT INTO conversation(conv_id,creator_uid,conv_type,private_uid_low,private_uid_high) VALUES(9,10,1,10,20);
 INSERT INTO friend(relation_id,uid,friend_uid,conv_id) VALUES(1,10,20,0)`).Error; err != nil {
		t.Fatal(err)
	}
	req := &pb.OpenConversationReq{Uid: 10, TargetUid: 20}
	reject := func() {
		t.Helper()
		if _, err := s.openPrivateConversation(ctx, req); err == nil {
			t.Fatal("restored without active membership")
		}
		// 好友的 conv_id 已在成员校验前补写，拒绝时整笔事务必须回滚。
		friend, err := s.friends.GetTx(ctx, chat, 10, 20)
		if err != nil || friend.ConvId != 0 {
			t.Fatalf("friend update survived rollback: %v %v", friend, err)
		}
		var n int64
		if err := chat.Model(&po.UserConversation{}).Count(&n).Error; err != nil || n != 0 {
			t.Fatalf("unexpected projection: %d %v", n, err)
		}
	}
	reject()
	if err := chat.Create(&po.ConversationMember{ConvId: 9, MemberUid: 10, MemberStatus: constant.ConversationMemberRemoved, MinVisibleSeq: 4, ClearSeq: 8}).Error; err != nil {
		t.Fatal(err)
	}
	reject()
	if err := chat.Exec("UPDATE conversation_member SET member_status=0 WHERE conv_id=9 AND member_uid=10").Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		resp, err := s.openPrivateConversation(ctx, req)
		if err != nil || resp.GetData().GetConvId() != 9 {
			t.Fatalf("open: %v %v", resp, err)
		}
		row, err := s.personal.Get(ctx, 10, 9)
		if err != nil || row.ClearSeq != 8 || row.MinVisibleSeq != 4 || row.StateVer != 1 {
			t.Fatalf("recovery or repeated open changed boundaries: %v %v", row, err)
		}
	}
}
