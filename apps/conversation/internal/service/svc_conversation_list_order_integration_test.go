package service

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"
	"lark/domain/query"
	"lark/domain/repo"
	pb "lark/pkg/proto/pb_conversation"
	history "lark/pkg/proto/pb_history"
)

type countingActivityQuery struct {
	query.ConversationActivityQuery
	candidates atomic.Int64
}

func (q *countingActivityQuery) CandidateIDs(ctx context.Context, uid uint64, afterTime uint64) ([]uint64, error) {
	q.candidates.Add(1)
	return q.ConversationActivityQuery.CandidateIDs(ctx, uid, afterTime)
}

func TestListActivityPageCacheKeepsAuthorizationLive(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	seedListOptimization(t, chat, message)
	activity := NewConversationActivity(
		repo.NewServiceStateRepository(chat), s.query.History,
		repo.NewConversationPublicActivityRepository(chat),
		repo.NewConversationPersonalActivityRepository(chat),
		query.NewConversationActivityQuery(chat),
	)
	s.query.Activity = activity
	for _, id := range []uint64{1, 2, 3} {
		if err := activity.Refresh(t.Context(), id, nil); err != nil {
			t.Fatal(err)
		}
	}
	counting := &countingActivityQuery{ConversationActivityQuery: activity.query}
	activity.query = counting
	request := &pb.ListReq{Uid: 42, Limit: 1}
	for range 2 {
		page, err := s.List(t.Context(), request)
		if err != nil || len(page.GetData().GetItems()) != 1 || page.Data.Items[0].Conversation.ConvId != 1 {
			t.Fatalf("cached first page: %+v %v", page, err)
		}
	}
	if counting.candidates.Load() != 1 {
		t.Fatalf("hot page scanned activity candidates %d times", counting.candidates.Load())
	}
	if err := chat.Exec("UPDATE user_conversation SET removed_ts=1,state_ver=state_ver+1 WHERE uid=42 AND conv_id=1").Error; err != nil {
		t.Fatal(err)
	}
	page, err := s.List(t.Context(), request)
	if err != nil || page.GetCode() != 0 || len(page.GetData().GetItems()) != 0 {
		t.Fatalf("cached page leaked removed conversation: %+v %v", page, err)
	}
	if counting.candidates.Load() != 1 {
		t.Fatalf("permission change rebuilt cached sort: %d", counting.candidates.Load())
	}
}

func TestListActivityCursorIgnoresPinnedAndKeepsSameMillisecondPages(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	seedListOptimization(t, chat, message)
	if err := chat.Exec("UPDATE user_conversation SET pinned_order=1 WHERE uid=42 AND conv_id=2").Error; err != nil {
		t.Fatal(err)
	}
	activity := NewConversationActivity(
		repo.NewServiceStateRepository(chat), s.query.History,
		repo.NewConversationPublicActivityRepository(chat),
		repo.NewConversationPersonalActivityRepository(chat),
		query.NewConversationActivityQuery(chat),
	)
	s.query.Activity = activity
	for _, id := range []uint64{1, 2, 3} {
		if err := activity.Refresh(t.Context(), id, nil); err != nil {
			t.Fatal(err)
		}
	}
	recent, err := s.List(t.Context(), &pb.ListReq{Uid: 42, Limit: 2, RecentFirst: true})
	if err != nil || recent.GetCode() != 0 || len(recent.GetData().GetItems()) != 2 ||
		recent.Data.Items[0].Conversation.ConvId != 3 || recent.Data.Items[1].Conversation.ConvId != 2 ||
		recent.Data.LatestCursor != "100:3" || recent.Data.NextCursor != "100:2" || !recent.Data.HasMore {
		t.Fatalf("recent activity page: %+v %v", recent, err)
	}
	cursor := ""
	for _, want := range []uint64{1, 2, 3} {
		page, err := s.List(t.Context(), &pb.ListReq{Uid: 42, Cursor: cursor, Limit: 1})
		if err != nil || page.GetCode() != 0 || len(page.GetData().GetItems()) != 1 || page.Data.Items[0].Conversation.ConvId != want {
			t.Fatalf("page after %q: %+v, %v; want %d", cursor, page, err, want)
		}
		cursor = page.Data.NextCursor
	}
	if cursor != "100:3" {
		t.Fatalf("cursor=%q", cursor)
	}
	if err := message.Exec(`INSERT INTO message(conv_id,msg_seq,srv_msg_id,sender_uid,msg_type,body,unread_mode,srv_ts,change_seq)
VALUES(1,2,4,7,1,'new',1,200,2);
UPDATE message_commit_head SET msg_seq=2,event_seq=2,total_msg_count=2,preview_msg_seq=2,preview_visible_from_seq=2,preview_srv_ts=200 WHERE conv_id=1`).Error; err != nil {
		t.Fatal(err)
	}
	if err := activity.Refresh(t.Context(), 1, nil); err != nil {
		t.Fatal(err)
	}
	page, err := s.List(t.Context(), &pb.ListReq{Uid: 42, Cursor: cursor, Limit: 1})
	if err != nil || len(page.GetData().GetItems()) != 1 || page.Data.Items[0].Conversation.ConvId != 1 || page.Data.NextCursor != "200:1" {
		t.Fatalf("new message did not advance activity cursor: %+v %v", page, err)
	}
}

func TestOrderAndMemberCountsAvoidHistoryScans(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	seedListOptimization(t, chat, message)
	// total 是排序容量测试预置的会话数。
	const total = 4000
	values := make([]string, 0, 500)
	for seq := 2; seq <= total; seq++ {
		values = append(values, fmt.Sprintf("(1,%d,%d,7,1,'history',1,%d,%d)", seq, 100000+seq, 100+seq, seq))
		if len(values) == 500 || seq == total {
			if err := message.Exec("INSERT INTO message(conv_id,msg_seq,srv_msg_id,sender_uid,msg_type,body,unread_mode,srv_ts,change_seq) VALUES " + strings.Join(values, ",")).Error; err != nil {
				t.Fatal(err)
			}
			values = values[:0]
		}
	}
	for _, sql := range []string{
		"UPDATE message_commit_head SET total_msg_count=4000,msg_seq=4000,event_seq=4000,preview_msg_seq=4000,preview_visible_from_seq=4000,preview_srv_ts=4100 WHERE conv_id=1",
		"INSERT INTO message_user_delete(conv_id,uid,msg_seq) VALUES(1,42,1),(1,42,20)",
	} {
		if err := message.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	advancePersonalMessageVersion(t, s, message, 1, 42)
	if err := message.Exec("UPDATE message_read_state SET msg_count=2 WHERE conv_id=1 AND uid=42").Error; err != nil {
		t.Fatal(err)
	}
	if err := chat.Exec("UPDATE user_conversation SET pinned_order=1,state_ver=state_ver+1 WHERE conv_id=2 AND uid=42").Error; err != nil {
		t.Fatal(err)
	}
	var displayReads, historyPages, previewRows atomic.Int64
	if err := chat.Callback().Query().After("gorm:query").Register("test:p2:projection", func(db *gorm.DB) {
		sql := db.Statement.SQL.String()
		if strings.Contains(sql, "conv_name") || strings.Contains(sql, "remark") {
			displayReads.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := message.Callback().Query().After("gorm:query").Register("test:p2:replay", func(db *gorm.DB) {
		sql := db.Statement.SQL.String()
		if strings.Contains(sql, "ORDER BY msg_seq DESC") {
			historyPages.Add(1)
		}
		if strings.Contains(sql, "FROM `message`") && strings.Contains(sql, "sender_uid,visibility_scope") {
			previewRows.Add(db.RowsAffected)
		}
	}); err != nil {
		t.Fatal(err)
	}
	ids, err := s.listOrder(t.Context(), 42)
	if err != nil || fmt.Sprint(ids) != "[2 3 1]" {
		t.Fatalf("global time order: %v %v", ids, err)
	}
	if displayReads.Load() != 0 || historyPages.Load() != 0 {
		t.Fatalf("order loaded display/unread history: display=%d history=%d", displayReads.Load(), historyPages.Load())
	}
	list := func(want uint64) {
		t.Helper()
		response, err := s.Details(t.Context(), &pb.DetailsReq{Uid: 42, ConvIds: []uint64{1}})
		if err != nil || len(response.GetData().GetItems()) != 1 || response.Data.Items[0].UnreadCount != want || response.Data.Items[0].Last.MsgSeq != 4000 {
			t.Fatalf("detail: %v %v want unread %d", response, err, want)
		}
	}
	list(3998) // Preview-only ordering must not poison accurate unread with zero.
	if previewRows.Load() > 2 || historyPages.Load() != 0 {
		t.Fatalf("preview rows=%d history pages=%d", previewRows.Load(), historyPages.Load())
	}
	if err := message.Exec("UPDATE message_read_state SET read_seq=2000,msg_count=2000,state_ver=state_ver+1 WHERE conv_id=1 AND uid=42").Error; err != nil {
		t.Fatal(err)
	}
	list(2000)
	if err := message.Exec("UPDATE message SET status=1,change_seq=4001 WHERE conv_id=1 AND msg_seq=3000; UPDATE message_commit_head SET total_msg_count=3999,event_seq=4001 WHERE conv_id=1").Error; err != nil {
		t.Fatal(err)
	}
	list(1999)
	if previewRows.Load() > 4 || historyPages.Load() != 0 {
		t.Fatal("counter difference scanned history")
	}
}

func TestListAggregatesRetryChangedBatch(t *testing.T) {
	s, chat, db := listIntegrationService(t)
	seedListOptimization(t, chat, db)
	if err := db.Exec("INSERT INTO message_read_state(conv_id,uid,has_deletes) VALUES(1,42,1)").Error; err != nil {
		t.Fatal(err)
	}
	var changed atomic.Bool
	s.query.History = measuredMessageQuery{MessageQueryServiceClient: s.query.History, metadata: func() {
		if changed.CompareAndSwap(false, true) {
			if err := db.Exec("UPDATE message_commit_head SET event_seq=event_seq+1 WHERE conv_id=1").Error; err != nil {
				t.Error(err)
			}
		}
	}}
	ids, err := s.listOrder(t.Context(), 42)
	if !changed.Load() || err != nil || fmt.Sprint(ids) != "[1 2 3]" {
		t.Errorf("order=%v err=%v", ids, err)
	}
	changed.Store(false)
	total, err := s.UnreadCount(t.Context(), &pb.UnreadCountReq{Uid: 42})
	if !changed.Load() || err != nil || total.GetData().GetUnreadCount() != 3 {
		t.Fatalf("total=%v err=%v", total, err)
	}
}

func TestActivityOrderRetriesChangedBatch(t *testing.T) {
	s, chat, db := listIntegrationService(t)
	seedListOptimization(t, chat, db)
	if err := db.Exec("INSERT INTO message_read_state(conv_id,uid,has_deletes) VALUES(1,42,1)").Error; err != nil {
		t.Fatal(err)
	}
	activity := NewConversationActivity(
		repo.NewServiceStateRepository(chat), s.query.History,
		repo.NewConversationPublicActivityRepository(chat),
		repo.NewConversationPersonalActivityRepository(chat),
		query.NewConversationActivityQuery(chat),
	)
	s.query.Activity = activity
	for _, id := range []uint64{1, 2, 3} {
		if err := activity.Refresh(t.Context(), id, nil); err != nil {
			t.Fatal(err)
		}
	}
	var changed atomic.Bool
	var sourceCalls atomic.Int64
	s.query.History = measuredMessageQuery{MessageQueryServiceClient: s.query.History, sources: func(_ context.Context, _ *history.MessageSourcesReq) {
		sourceCalls.Add(1)
	}, metadata: func() {
		if changed.CompareAndSwap(false, true) {
			if err := db.Exec("UPDATE message_commit_head SET event_seq=event_seq+1 WHERE conv_id=1").Error; err != nil {
				t.Error(err)
			}
		}
	}}
	order, err := s.activityOrderEntries(t.Context(), 42, 0)
	if !changed.Load() || err != nil || len(order) != 3 || sourceCalls.Load() < 2 {
		t.Fatalf("activity order did not retry changed source: order=%v source calls=%d err=%v", order, sourceCalls.Load(), err)
	}
}
