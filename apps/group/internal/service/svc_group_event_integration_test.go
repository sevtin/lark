package service

import (
	"errors"
	"google.golang.org/protobuf/proto"
	"lark/apps/internal/socialtest"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	event "lark/pkg/proto/pb_event"
	pb "lark/pkg/proto/pb_group"
	"testing"
)

func TestRelationGroupRequestNotificationsAndApprovalScopes(t *testing.T) {
	db, _ := socialtest.Databases(t)
	if err := xsnowflake.NewSnowflake(34); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&po.Conversation{ConvId: 9, ConvType: constant.ConversationTypeGroup, MemberCount: 4, MemberVer: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&po.GroupConfig{ConfigId: 1, ConvId: 9, JoinPolicy: constant.GroupJoinPolicyApproval, MemberLimit: 100}).Error; err != nil {
		t.Fatal(err)
	}
	members := []po.ConversationMember{
		{ConvId: 9, MemberUid: 10, Role: constant.ConversationRoleOwner},
		{ConvId: 9, MemberUid: 20, Role: constant.ConversationRoleAdmin, AdminRights: constant.ConversationAdminInvite},
		{ConvId: 9, MemberUid: 30, Role: constant.ConversationRoleAdmin, AdminRights: constant.ConversationAdminManageMembers},
		{ConvId: 9, MemberUid: 40},
		{ConvId: 9, MemberUid: 50, Role: constant.ConversationRoleAdmin, AdminRights: constant.ConversationAdminInvite, MemberStatus: constant.ConversationMemberLeft},
	}
	if err := db.Create(&members).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&po.UserConversation{Uid: 40, ConvId: 9, ConvType: constant.ConversationTypeGroup, StateVer: 1}).Error; err != nil {
		t.Fatal(err)
	}
	calls := 0
	s := &groupService{db: db, nowMillis: func() int64 { return 1000 }, conversations: repo.NewConversationRepository(db), members: repo.NewConversationMemberRepository(db), configs: repo.NewGroupConfigRepository(db), requests: repo.NewGroupRequestRepository(db), states: repo.NewUserListStateRepository(db), personal: repo.NewUserConversationRepository(db), syncPending: repo.NewConversationSyncPendingRepository(db), events: groupEventRecorder{send: func(targets []uint64, kind event.EventType, body proto.Message) error {
		calls++
		switch kind {
		case event.EventType_EVENT_TYPE_GROUP_REQUEST:
			var count int64
			if err := db.Model(&po.GroupRequest{}).Where("request_id=?", body.(*event.GroupRequestEvent).RequestId).Count(&count).Error; err != nil || count != 1 {
				t.Fatalf("request was not committed before event: %d %v", count, err)
			}
			if len(targets) != 2 || targets[0] != 10 || targets[1] != 20 {
				t.Fatalf("invalid reviewer snapshot: %v", targets)
			}
		case event.EventType_EVENT_TYPE_GROUP_MEMBER_REMOVED:
			var current po.ConversationMember
			if err := db.Where("conv_id=9 AND member_uid=40").Take(&current).Error; err != nil || current.MemberStatus != constant.ConversationMemberRemoved {
				t.Fatalf("removal not committed: %v %v", current, err)
			}
			personal, err := repo.NewUserConversationRepository(db).Get(t.Context(), 40, 9)
			if err != nil || personal.MemberStatus != current.MemberStatus || personal.RemovedTs == 0 || personal.StateVer != 2 {
				t.Fatalf("removal did not revoke list access before notification: %v %v", personal, err)
			}
			if len(targets) != 1 || targets[0] != 40 || body.(*event.GroupMemberRemovedEvent).MemberVer != current.MemberVer {
				t.Fatalf("removal event=%v targets=%v", body, targets)
			}
		default:
			t.Fatalf("unexpected event type %v", kind)
		}
		return errors.New("simulated publish failure after commit")
	}}}
	for range 2 {
		resp, err := s.sendRequest(t.Context(), &pb.SendRequestReq{Uid: 60, ConvId: 9, RequestMsg: "join"})
		if err != nil || resp.Code != 0 {
			t.Fatalf("send request=%v %v", resp, err)
		}
	}
	if calls != 1 {
		t.Fatalf("duplicate request published %d events", calls)
	}
	s.profiles = repo.NewUserProfileRepository(db)
	if err := db.Create(&po.GroupRequest{RequestId: 1, ConvId: 9, ApplicantUid: 61, ExpiresTs: 999}).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		uid  int64
		sent bool
		want int
	}{
		{10, false, 1}, {20, false, 1}, {30, false, 0}, {40, false, 0}, {50, false, 0}, {60, true, 1}, {61, true, 0},
	} {
		resp, err := s.RequestList(t.Context(), &pb.RequestListReq{Uid: tc.uid, Sent: tc.sent, Pending: true})
		if err != nil || resp.Code != 0 || len(resp.Data.Items) != tc.want {
			t.Fatalf("uid=%d sent=%t list=%v error=%v", tc.uid, tc.sent, resp, err)
		}
	}
	for attempt := 0; attempt < 2; attempt++ {
		resp, err := s.removeMember(t.Context(), &pb.RemoveMemberReq{Uid: 10, ConvId: 9, TargetUid: 40})
		if err != nil || attempt == 0 && resp.Code != 0 || attempt == 1 && resp.Code == 0 {
			t.Fatalf("remove response=%v error=%v", resp, err)
		}
	}
	if calls != 2 {
		t.Fatalf("removal or retry published unexpected events: %d", calls)
	}
}
