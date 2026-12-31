package service

import (
	"github.com/bytedance/sonic"
	"strings"
	"testing"

	"lark/apps/internal/socialtest"
	"lark/domain/repo"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	"lark/pkg/eventwire"
	pb "lark/pkg/proto/pb_friend"
)

func TestRelationAcceptReapplicationRemovesOnlyReceiverBlacklistAtomically(t *testing.T) {
	db, _ := socialtest.Databases(t)
	if err := xsnowflake.NewSnowflake(37); err != nil {
		t.Fatal(err)
	}
	s := &friendService{
		db: db, nowMillis: func() int64 { return 1234 },
		conversations: repo.NewConversationRepository(db), members: repo.NewConversationMemberRepository(db),
		accounts: repo.NewUserAccountRepository(db), profiles: repo.NewUserProfileRepository(db),
		friends: repo.NewFriendRepository(db), requests: repo.NewFriendRequestRepository(db), blocks: repo.NewUserBlockRepository(db),
		states: repo.NewUserListStateRepository(db), personal: repo.NewUserConversationRepository(db),
		syncPending: repo.NewConversationSyncPendingRepository(db),
		users:       relationUsers{policy: constant.FriendPolicyAllow}, relationTips: blacklistTips{},
		events: eventwire.NewSender(&relationPublisher{}),
	}
	if err := db.Exec("INSERT INTO user_account(uid,country_code,phone,account_id,password_hash) VALUES(20,'+86','13000000020','friend020',REPEAT('0',32)); INSERT INTO user_profile(uid,nickname,first_name,last_name,timezone,avatar_medium,avatar_large) VALUES(20,'公开昵称','私有名','私有姓','Asia/Tokyo','private-medium','private-large');").Error; err != nil {
		t.Fatal(err)
	}
	initial, err := s.sendRequest(t.Context(), &pb.SendRequestReq{Uid: 10, TargetUid: 20})
	if err != nil || initial.Code != 0 {
		t.Fatalf("establish: %v %v", initial, err)
	}
	friend, err := s.friends.Get(t.Context(), 10, 20)
	if err != nil {
		t.Fatal(err)
	}
	convID := friend.ConvId
	if _, err := s.block(t.Context(), &pb.BlockReq{Uid: 10, TargetUid: 20}); err != nil {
		t.Fatal(err)
	}
	baseline, err := s.loadList(t.Context(), &pb.ListReq{Uid: 10, Full: true})
	if err != nil || len(baseline.Data.Items) != 0 {
		t.Fatalf("blocked contact still visible: %v %v", baseline, err)
	}
	detail, err := s.Detail(t.Context(), &pb.DetailReq{Uid: 10, TargetUid: 20})
	if err != nil || detail.Code != 0 || !detail.Data.Blocked || detail.Data.Profile.AccountId != "friend020" {
		t.Fatalf("owned blacklisted friend detail: %v %v", detail, err)
	}
	encoded, err := sonic.Marshal(detail.Data)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"私有名", "私有姓", "private-medium", "private-large", "13000000020", "Asia/Tokyo"} {
		if strings.Contains(string(encoded), private) {
			t.Fatalf("private friend data exposed: %s", encoded)
		}
	}
	if _, err := s.delete(t.Context(), &pb.DeleteReq{Uid: 20, TargetUid: 10}); err != nil {
		t.Fatal(err)
	}
	for _, req := range []*pb.DetailReq{{Uid: 20, TargetUid: 10}, {Uid: 30, TargetUid: 20}} {
		response, err := s.Detail(t.Context(), req)
		if err != nil || response.Code != constant.FRIEND_RESULT_NOT_FOUND || response.Data != nil {
			t.Fatalf("unowned/deleted friend detail disclosed: %v %v", response, err)
		}
	}
	// 目标默认允许直接添加，黑名单恢复申请仍必须等待明确审批。
	reapplied, err := s.sendRequestOnce(t.Context(), &pb.SendRequestReq{Uid: 20, TargetUid: 10})
	if err != nil || reapplied.Code != 0 || reapplied.Data.Status != constant.SocialRequestPending {
		t.Fatalf("blocked reapplication bypassed approval: %v %v", reapplied, err)
	}
	block, err := s.blocks.Get(t.Context(), 10, 20)
	if err != nil || block.DeletedTs != 0 {
		t.Fatalf("reapplication cleared blacklist before acceptance: %v %v", block, err)
	}
	s.syncPending = blacklistPendingFailure{}
	if response, err := s.acceptRequestOnce(t.Context(), &pb.AcceptRequestReq{Uid: 10, RequestId: reapplied.Data.RequestId}); err == nil || response != nil {
		t.Fatalf("partial acceptance acknowledged: %v %v", response, err)
	}
	block, err = s.blocks.Get(t.Context(), 10, 20)
	if err != nil || block.DeletedTs != 0 {
		t.Fatalf("blacklist removal survived rollback: %v %v", block, err)
	}
	pending, err := s.requests.GetTx(t.Context(), db, reapplied.Data.RequestId)
	if err != nil || pending.Status != constant.SocialRequestPending {
		t.Fatalf("request approval survived rollback: %v %v", pending, err)
	}
	s.syncPending = repo.NewConversationSyncPendingRepository(db)
	accepted, err := s.acceptRequest(t.Context(), &pb.AcceptRequestReq{Uid: 10, RequestId: reapplied.Data.RequestId})
	if err != nil || accepted.Code != 0 {
		t.Fatalf("accept reapplication: %v %v", accepted, err)
	}
	block, err = s.blocks.Get(t.Context(), 10, 20)
	if err != nil || block.DeletedTs == 0 {
		t.Fatalf("acceptance did not clear receiver blacklist: %v %v", block, err)
	}
	restored, err := s.loadList(t.Context(), &pb.ListReq{Uid: 10, StateId: baseline.Data.StateId, AfterVer: baseline.Data.Ver, AfterId: ^uint64(0)})
	if err != nil || len(restored.Data.Items) != 1 || restored.Data.Items[0].FriendUid != 20 || restored.Data.Items[0].Blocked {
		t.Fatalf("approval did not restore contact incrementally: %v %v", restored, err)
	}
	mutual, err := s.friends.IsMutual(t.Context(), 10, 20)
	if err != nil || !mutual {
		t.Fatalf("mutual relationship not restored: %v %v", mutual, err)
	}
	for _, uid := range []uint64{10, 20} {
		ids, err := s.personal.FindActiveIDs(t.Context(), uid, []uint64{convID})
		if err != nil || len(ids) != 1 {
			t.Fatalf("uid=%d conversation not restored: %v %v", uid, ids, err)
		}
	}
}
