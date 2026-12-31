package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gorm.io/gorm"

	"lark/apps/internal/socialtest"
	"lark/domain/po"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	pb "lark/pkg/proto/pb_friend"
	msg "lark/pkg/proto/pb_msg"
)

type blacklistTips struct{}

func (blacklistTips) Send(context.Context, uint64, uint32, uint64, msg.MsgOperation, uint64, []uint64, uint64) {
}

type blacklistPendingFailure struct {
	repo.ConversationSyncPendingRepository
}

func (blacklistPendingFailure) EnqueueTx(context.Context, *gorm.DB, uint64, uint64) error {
	return errors.New("sync pending unavailable")
}

func TestRelationBlacklistDirectionsListVisibilityAndRecovery(t *testing.T) {
	db, _ := socialtest.Databases(t)
	if err := xsnowflake.NewSnowflake(36); err != nil {
		t.Fatal(err)
	}
	s := &friendService{
		db: db, nowMillis: func() int64 { return 1234 },
		conversations: repo.NewConversationRepository(db), members: repo.NewConversationMemberRepository(db),
		friends: repo.NewFriendRepository(db), requests: repo.NewFriendRequestRepository(db), blocks: repo.NewUserBlockRepository(db),
		profiles: repo.NewUserProfileRepository(db),
		states:   repo.NewUserListStateRepository(db), personal: repo.NewUserConversationRepository(db),
		syncPending: repo.NewConversationSyncPendingRepository(db), privateAccess: query.NewPrivateAccessQuery(db),
		users: relationUsers{policy: constant.FriendPolicyAllow}, relationTips: blacklistTips{},
	}
	if err := s.profiles.CreateTx(t.Context(), db, &po.UserProfile{UID: 20, Nickname: "被拉黑好友", AvatarSmall: "blocked-avatar"}); err != nil {
		t.Fatal(err)
	}
	for _, target := range []uint64{20, 30} {
		response, err := s.sendRequest(t.Context(), &pb.SendRequestReq{Uid: 10, TargetUid: target})
		if err != nil || response.GetCode() != 0 {
			t.Fatalf("establish friendship: %v %v", response, err)
		}
	}
	list := func(req *pb.ListReq) *pb.ListData {
		t.Helper()
		response, err := s.loadList(t.Context(), req)
		if err != nil || response.GetCode() != 0 {
			t.Fatalf("list: %v %v", response, err)
		}
		return response.Data
	}
	baseline := list(&pb.ListReq{Uid: 10, Full: true})
	if len(baseline.Items) != 2 {
		t.Fatalf("initial contacts: %v", baseline)
	}
	peerBaseline := list(&pb.ListReq{Uid: 20, Full: true})
	friend, err := s.friends.Get(t.Context(), 10, 20)
	if err != nil {
		t.Fatal(err)
	}
	id := friend.ConvId
	visible := func(uid uint64, want bool) {
		t.Helper()
		ids, err := s.personal.FindActiveIDs(t.Context(), uid, []uint64{id})
		if err != nil || (len(ids) == 1) != want {
			t.Fatalf("uid=%d list visible=%t: %v %v", uid, want, ids, err)
		}
		versions, err := s.personal.FindVersions(t.Context(), uid, []uint64{id})
		if err != nil || (len(versions) == 1) != want {
			t.Fatalf("uid=%d details visible=%t: %v %v", uid, want, versions, err)
		}
	}
	permission := func(uid int64, want bool) {
		t.Helper()
		resp, err := s.Access(t.Context(), &pb.AccessReq{Uid: uid, ConvId: id, ConvType: 1, IncludeRemark: true})
		if err != nil || resp.Code != 0 || msgpolicy.CanSend(resp.Data, msg.MsgType_MSG_TYPE_TEXT) != want {
			t.Fatalf("uid=%d send=%t: %v %v", uid, want, resp, err)
		}
		batch, err := s.BatchAccess(t.Context(), &pb.BatchAccessReq{Uid: uid, ConvIds: []uint64{id}, ConvType: 1})
		if err != nil || len(batch.Data) != 1 || msgpolicy.CanSend(batch.Data[0], msg.MsgType_MSG_TYPE_MERGE_FORWARD) != want {
			t.Fatalf("uid=%d batch send=%t: %v %v", uid, want, batch, err)
		}
		read, err := s.Access(t.Context(), &pb.AccessReq{Uid: uid, ConvId: id, ConvType: 1, ReadOnly: true})
		if err != nil || read.Code != 0 || read.Data.MemberUid != uint64(uid) {
			t.Fatalf("blacklist revoked history access: %v %v", read, err)
		}
	}
	visible(10, true)
	visible(20, true)
	blocked, err := s.block(t.Context(), &pb.BlockReq{Uid: 10, TargetUid: 20})
	if err != nil || blocked.GetCode() != 0 {
		t.Fatalf("block: %v %v", blocked, err)
	}
	delta := list(&pb.ListReq{Uid: 10, StateId: baseline.StateId, AfterVer: baseline.Ver, AfterId: ^uint64(0)})
	if len(delta.Items) != 1 || delta.Items[0].FriendUid != 20 || !delta.Items[0].Blocked || delta.Items[0].DeletedTs != 0 {
		t.Fatalf("block did not publish contact removal: %v", delta)
	}
	blockedList, err := s.loadBlockedList(t.Context(), &pb.BlockedListReq{Uid: 10})
	if err != nil || len(blockedList.Data.Items) != 1 || blockedList.Data.Items[0].Nickname != "被拉黑好友" || blockedList.Data.Items[0].AvatarSmall != "blocked-avatar" {
		t.Fatalf("blocked list missing authoritative public display: %v %v", blockedList, err)
	}
	full := list(&pb.ListReq{Uid: 10, Full: true})
	if len(full.Items) != 1 || full.Items[0].FriendUid != 30 {
		t.Fatalf("blocked contact in full list: %v", full)
	}
	firstPage := list(&pb.ListReq{Uid: 10, Full: true, Limit: 1})
	lastPage := list(&pb.ListReq{Uid: 10, Full: true, Limit: 1, StateId: firstPage.StateId, ExpectedVer: &firstPage.Ver, AfterVer: firstPage.NextVer, AfterId: firstPage.NextId})
	if !firstPage.HasMore || len(firstPage.Items) != 1 || len(lastPage.Items) != 0 || lastPage.HasMore || lastPage.NextVer != firstPage.Ver {
		t.Fatalf("blocked page did not finish cursor: %v %v", firstPage, lastPage)
	}
	peerDelta := list(&pb.ListReq{Uid: 20, StateId: peerBaseline.StateId, AfterVer: peerBaseline.Ver, AfterId: ^uint64(0)})
	if len(peerDelta.Items) != 0 || peerDelta.Ver != peerBaseline.Ver {
		t.Fatalf("block changed peer contacts: %v", peerDelta)
	}
	if active, err := s.friends.IsActive(t.Context(), 10, 20); err != nil || !active {
		t.Fatalf("block deleted friendship: %t %v", active, err)
	}
	visible(10, false)
	visible(20, true)
	permission(10, false)
	permission(20, false)
	before, err := s.personal.GetTx(t.Context(), db, 10, id)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := s.openPrivateConversation(t.Context(), &pb.OpenConversationReq{Uid: 10, TargetUid: 20})
	if err != nil || opened.GetData().GetConvId() != id {
		t.Fatalf("blocker cannot open existing history: %v %v", opened, err)
	}
	visible(10, false)
	if response, err := s.block(t.Context(), &pb.BlockReq{Uid: 10, TargetUid: 20}); err != nil || response.GetCode() != 0 {
		t.Fatalf("duplicate block: %v %v", response, err)
	}
	duplicate := list(&pb.ListReq{Uid: 10, StateId: delta.StateId, AfterVer: delta.Ver, AfterId: ^uint64(0)})
	if duplicate.Ver != delta.Ver || len(duplicate.Items) != 0 {
		t.Fatalf("duplicate block advanced contact stream: %v", duplicate)
	}
	after, err := s.personal.GetTx(t.Context(), db, 10, id)
	if err != nil || after.StateVer != before.StateVer {
		t.Fatalf("open/duplicate block changed hidden projection: %v %v", after, err)
	}
	if response, err := s.unblock(t.Context(), &pb.UnblockReq{Uid: 10, TargetUid: 20}); err != nil || response.GetCode() != 0 {
		t.Fatalf("unblock: %v %v", response, err)
	}
	restored := list(&pb.ListReq{Uid: 10, StateId: delta.StateId, AfterVer: delta.Ver, AfterId: ^uint64(0)})
	if len(restored.Items) != 1 || restored.Items[0].Blocked || restored.Items[0].FriendUid != 20 {
		t.Fatalf("unblock did not restore contact: %v", restored)
	}
	visible(10, true)
	permission(10, true)
	permission(20, true)
	for _, uid := range []int64{10, 20} {
		if response, err := s.block(t.Context(), &pb.BlockReq{Uid: uid, TargetUid: uint64(30 - uid)}); err != nil || response.GetCode() != 0 {
			t.Fatalf("mutual block: %v %v", response, err)
		}
	}
	if response, err := s.unblock(t.Context(), &pb.UnblockReq{Uid: 10, TargetUid: 20}); err != nil || response.GetCode() != 0 {
		t.Fatalf("one-sided unblock: %v %v", response, err)
	}
	visible(10, true)
	visible(20, false)
	permission(10, false)
	permission(20, false)
	if _, err := s.block(t.Context(), &pb.BlockReq{Uid: 10, TargetUid: 20}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.delete(t.Context(), &pb.DeleteReq{Uid: 10, TargetUid: 20}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.unblock(t.Context(), &pb.UnblockReq{Uid: 10, TargetUid: 20}); err != nil {
		t.Fatal(err)
	}
	visible(10, false)
	deletedContacts := list(&pb.ListReq{Uid: 10, Full: true})
	if len(deletedContacts.Items) != 1 || deletedContacts.Items[0].FriendUid != 30 {
		t.Fatalf("unblock resurrected deleted contact: %v", deletedContacts)
	}
	// 同步待办失败必须同时回滚黑名单和会话列表，不能返回半完成状态。
	s.syncPending = blacklistPendingFailure{}
	if response, err := s.block(t.Context(), &pb.BlockReq{Uid: 10, TargetUid: 30}); err == nil || response != nil {
		t.Fatalf("acknowledged partial block: %v %v", response, err)
	}
	if block, err := s.blocks.Get(t.Context(), 10, 30); !errors.Is(err, gorm.ErrRecordNotFound) || block != nil {
		t.Fatalf("blacklist survived rollback: %v %v", block, err)
	}
	other, err := s.friends.Get(t.Context(), 10, 30)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := s.personal.FindActiveIDs(t.Context(), 10, []uint64{other.ConvId})
	if err != nil || len(ids) != 1 {
		t.Fatalf("conversation change survived rollback: %v %v", ids, err)
	}
	// 部署迁移：旧行为仅保存黑名单，既有有效会话尚未移除。
	if err := s.blocks.CreateTx(t.Context(), db, &po.UserBlock{BlockId: 100, Uid: 10, BlockedUid: 30}); err != nil {
		t.Fatal(err)
	}
	_, file, _, _ := runtime.Caller(0)
	migration, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "scripts/mysql/migrations/202612270002_blocked_conversation_visibility.sql"))
	if err != nil {
		t.Fatal(err)
	}
	sql := strings.ReplaceAll(string(migration), "USE `chat`;", "USE `"+db.Migrator().CurrentDatabase()+"`;")
	for range 2 {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatalf("migrate existing blacklist visibility: %v", err)
		}
	}
	ids, err = s.personal.FindActiveIDs(t.Context(), 10, []uint64{other.ConvId})
	if err != nil || len(ids) != 0 {
		t.Fatalf("existing blacklist still listed after migration: %v %v", ids, err)
	}
	if _, err := s.personal.GetTx(t.Context(), db, 10, other.ConvId); err != nil {
		t.Fatalf("migration removed history projection: %v", err)
	}
	oldContacts := list(&pb.ListReq{Uid: 10, Full: true})
	migration, err = os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "scripts/mysql/migrations/202612270003_blocked_contact_visibility.sql"))
	if err != nil {
		t.Fatal(err)
	}
	sql = strings.ReplaceAll(string(migration), "USE `chat`;", "USE `"+db.Migrator().CurrentDatabase()+"`;")
	for range 2 {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatalf("migrate blocked contact visibility: %v", err)
		}
	}
	migrated := list(&pb.ListReq{Uid: 10, StateId: oldContacts.StateId, AfterVer: oldContacts.Ver, AfterId: ^uint64(0)})
	if len(migrated.Items) != 1 || migrated.Items[0].FriendUid != 30 || !migrated.Items[0].Blocked {
		t.Fatalf("migration failed to publish contact removal: %v", migrated)
	}
	if full := list(&pb.ListReq{Uid: 10, Full: true}); len(full.Items) != 0 {
		t.Fatalf("migration left blocked contacts: %v", full)
	}

}
