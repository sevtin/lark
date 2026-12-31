package service

import (
	"strconv"
	"testing"

	"lark/apps/internal/socialtest"
	"lark/domain/repo"
	"lark/pkg/common/xsnowflake"
	pb "lark/pkg/proto/pb_group"
)

func TestRelationNewGroupSearchDefaultAndOwnerToggle(t *testing.T) {
	db, _ := socialtest.Databases(t)
	if err := xsnowflake.NewSnowflake(35); err != nil {
		t.Fatal(err)
	}
	s := &groupService{
		db:            db,
		nowMillis:     func() int64 { return 1000 },
		users:         relationUsers{},
		conversations: repo.NewConversationRepository(db),
		configs:       repo.NewGroupConfigRepository(db),
		members:       repo.NewConversationMemberRepository(db),
		states:        repo.NewUserListStateRepository(db),
		personal:      repo.NewUserConversationRepository(db),
		syncPending:   repo.NewConversationSyncPendingRepository(db),
	}
	created, err := s.create(t.Context(), &pb.CreateReq{Uid: 10, ConvName: "默认可搜索群"})
	if err != nil || created.GetCode() != 0 {
		t.Fatalf("create group: response=%v error=%v", created, err)
	}
	convID := created.Data.Conversation.ConvId
	cfg, err := s.configs.Get(t.Context(), convID)
	if err != nil || cfg.SearchEnabled != 1 || cfg.MemberLimit != defaultGroupMemberLimit {
		t.Fatalf("new group defaults: config=%v error=%v", cfg, err)
	}
	for index, enabled := range []bool{true, false, true} {
		if index > 0 {
			updated, err := s.updateConfig(t.Context(), &pb.UpdateConfigReq{Uid: 10, ConvId: convID, SearchEnabled: &enabled})
			if err != nil || updated.GetCode() != 0 {
				t.Fatalf("set search=%t: response=%v error=%v", enabled, updated, err)
			}
		}
		for _, keyword := range []string{"默认可搜索", strconv.FormatUint(convID, 10)} {
			resp, err := s.loadSearch(t.Context(), &pb.SearchReq{Uid: 20, Keyword: keyword})
			if err != nil {
				t.Fatal(err)
			}
			found := len(resp.Data.Items) == 1 && resp.Data.Items[0].ConvId == convID
			if found != enabled || (!enabled && len(resp.Data.Items) != 0) {
				t.Fatalf("keyword=%s enabled=%t response=%v", keyword, enabled, resp)
			}
		}
	}
}
