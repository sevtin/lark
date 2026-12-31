package service

import (
	"testing"

	group "lark/pkg/proto/dto_group"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_conversation"
	history "lark/pkg/proto/pb_history"
)

func TestMemberUnread(t *testing.T) {
	for _, tc := range []struct {
		total, base int64
		want        uint64
		invalid     bool
	}{
		{100, 40, 60, false}, {0, -3, 3, false}, {100, 100, 0, false}, {1, 2, 0, true}, {-1, -2, 0, true},
	} {
		got, err := memberUnread(tc.total, tc.base)
		if got != tc.want || (err != nil) != tc.invalid {
			t.Fatalf("%+v got %d %v", tc, got, err)
		}
	}
}

func TestStoredMemberUnreadClampsRecallLag(t *testing.T) {
	for _, tc := range []struct {
		total, base int64
		want        uint64
		invalid     bool
	}{
		{100, 40, 60, false}, {0, -3, 3, false}, {0, 1, 0, false}, {-1, 0, 0, true},
	} {
		got, err := storedMemberUnread(tc.total, tc.base)
		if got != tc.want || (err != nil) != tc.invalid {
			t.Fatalf("%+v got %d %v", tc, got, err)
		}
	}
}

func TestMemberCountNeedsNoHistory(t *testing.T) {
	v := &conversationSource{
		info:     &group.ConversationListInfo{ConvId: 1},
		settings: &group.ConversationListSettings{},
		head:     &dto.CommitPosition{MsgSeq: 999999, TotalMsgCount: 400},
		read:     &dto.ReadPosition{ReadSeq: 20, MsgCount: 23},
	}
	counts, err := new(conversationService).unreadCounts(t.Context(), 42, []*conversationSource{v})
	if err != nil || counts[1] != 377 {
		t.Fatalf("counts=%v err=%v", counts, err)
	}
}

func TestMemberCountsWithHistoryBoundaries(t *testing.T) {
	s, chat, db := listIntegrationService(t)
	seedListOptimization(t, chat, db)
	if err := db.Exec(`
 INSERT INTO message(conv_id,msg_seq,srv_msg_id,sender_uid,msg_type,body,unread_mode,srv_ts,change_seq)
 VALUES(1,2,4,7,1,'short',1,200,2),(2,100,5,42,1,'own',1,200,2);
 UPDATE message_commit_head SET msg_seq=IF(conv_id=1,2,100),event_seq=2,total_msg_count=2,
 preview_msg_seq=msg_seq,preview_visible_from_seq=msg_seq,preview_srv_ts=200 WHERE conv_id IN (1,2);
 INSERT INTO message_read_state(conv_id,uid,msg_count) VALUES(2,42,1);`).Error; err != nil {
		t.Fatal(err)
	}
	if err := chat.Exec("UPDATE conversation_member SET min_visible_seq=2 WHERE conv_id=1; UPDATE user_conversation SET min_visible_seq=2,state_ver=state_ver+1 WHERE conv_id=1; UPDATE conversation_member SET clear_seq=90 WHERE conv_id=2; UPDATE user_conversation SET clear_seq=90,state_ver=state_ver+1 WHERE conv_id=2").Error; err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	total, err := s.UnreadCount(ctx, &pb.UnreadCountReq{Uid: 42})
	if err != nil || total.GetData().GetUnreadCount() != 2 {
		t.Fatalf("total=%v err=%v", total, err)
	}
	for range 2 {
		items, err := s.listItems(ctx, 42, []uint64{1, 2, 3})
		if err != nil || len(items) != 3 {
			t.Fatalf("items=%v err=%v", items, err)
		}
		for i, want := range []uint64{1, 0, 1} {
			if items[i].GetUnreadCount() != want {
				t.Fatalf("item %d: %v", i, items[i])
			}
		}
	}
}

func TestMemberCountBatchOrder(t *testing.T) {
	s, chat, db := listIntegrationService(t)
	seedListOptimization(t, chat, db)
	req := &history.MessageCountBasesReq{Uid: 42}
	for i := 0; i < conversationScanBatchSize; i++ {
		req.Boundaries = append(req.Boundaries, &history.MessageCountBoundary{
			ConvId: 1, Lower: uint64(i % 2), High: 2, TotalMsgCount: 1,
		})
	}
	resp, err := s.query.History.MessageCountBases(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	bases := resp.GetData()
	if len(bases) != len(req.Boundaries) {
		t.Fatalf("got %d bases", len(bases))
	}
	for i, base := range bases {
		if base != int64(i%2) {
			t.Fatalf("base[%d]=%d", i, base)
		}
	}
}
