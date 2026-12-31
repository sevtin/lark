package service

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	pb "lark/pkg/proto/pb_conversation"
)

func TestListSyncVersionHeadsIntegration(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	execSQL := func(db *gorm.DB, query string) {
		t.Helper()
		if err := db.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	// 10000 conversations for one account, plus 10000 members in the first group.
	for start := 1; start <= 10000; start += 1000 {
		convs, members, personal, groupMembers, groupPersonal := []string{}, []string{}, []string{}, []string{}, []string{}
		for id := start; id < start+1000; id++ {
			convs = append(convs, fmt.Sprintf("(%d,42,2)", id))
			members = append(members, fmt.Sprintf("(%d,42)", id))
			personal = append(personal, fmt.Sprintf("(42,%d,2,1)", id))
			groupMembers = append(groupMembers, fmt.Sprintf("(1,%d)", 100000+id))
			groupPersonal = append(groupPersonal, fmt.Sprintf("(%d,1,2,1)", 100000+id))
		}
		execSQL(chat, "INSERT INTO conversation(conv_id,creator_uid,conv_type) VALUES"+strings.Join(convs, ","))
		execSQL(chat, "INSERT INTO conversation_member(conv_id,member_uid) VALUES"+strings.Join(append(members, groupMembers...), ","))
		execSQL(chat, "INSERT INTO user_conversation(uid,conv_id,conv_type,state_ver) VALUES"+strings.Join(append(personal, groupPersonal...), ","))
	}
	var queryCount, fullReads atomic.Int64
	var measuring atomic.Bool
	for _, db := range []*gorm.DB{chat, message} {
		err := db.Callback().Query().After("gorm:query").Register("test:compact-sync", func(db *gorm.DB) {
			if !measuring.Load() {
				return
			}
			if _, tx := db.Statement.ConnPool.(gorm.TxCommitter); tx {
				t.Error("sync read opened a transaction")
			}
			queryCount.Add(1)
			sql := db.Statement.SQL.String()
			if strings.Contains(sql, "conversation_member") || strings.Contains(sql, "conv_name") || strings.Contains(sql, "remark") || strings.Contains(sql, "message_user_delete") || strings.Contains(sql, "preview_msg_seq") || strings.Contains(sql, "`body`") {
				fullReads.Add(1)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	syncPage := func(req *pb.SyncReq) *materializedSyncPage {
		t.Helper()
		if req.Limit == 0 {
			req.Limit = 50
		}
		req.Uid = 42
		if !measuring.Load() {
			drainSyncIndexes(t, s)
		}
		return syncAndMaterialize(t, s, req)
	}
	first := syncPage(&pb.SyncReq{})
	if len(first.Items) != 50 || !first.Full || !first.HasMore {
		t.Fatalf("first page: %v", first)
	}
	cursor := first.NextCursor
	count, pages := len(first.Items), 1
	var baseline *materializedSyncPage
	for {
		baseline = syncPage(&pb.SyncReq{Limit: 500, Cursor: cursor})
		count += len(baseline.Items)
		pages++
		if !baseline.HasMore {
			break
		}
		cursor = baseline.NextCursor
	}
	if count != 10000 || pages != 21 {
		t.Fatalf("pagination: count=%d pages=%d", count, pages)
	}
	measuring.Store(true)
	start := time.Now()
	unchanged := syncPage(&pb.SyncReq{Limit: 50, SyncToken: baseline.SyncToken})
	elapsed := time.Since(start)
	measuring.Store(false)
	// Two index heads plus two business-epoch checks; no per-conversation reads.
	if queryCount.Load() != 4 || fullReads.Load() != 0 {
		t.Fatalf("unchanged SQL: count=%d full=%d", queryCount.Load(), fullReads.Load())
	}
	if unchanged.Full || len(unchanged.Items) != 0 || unchanged.SyncToken != baseline.SyncToken {
		t.Fatalf("unchanged response: %v", unchanged)
	}
	// Retry uses the same completed baseline instead of forcing a full reset.
	again := syncPage(&pb.SyncReq{SyncToken: baseline.SyncToken})
	if again.SyncToken != baseline.SyncToken || len(again.Items) != 0 {
		t.Fatalf("unchanged retry: %v", again)
	}

	// A shared group message updates no user's chat row; only a changed page is materialized.
	var personalBefore, personalAfter uint64
	if err := chat.Table("user_conversation").Select("SUM(state_ver)").Scan(&personalBefore).Error; err != nil {
		t.Fatal(err)
	}
	tx, err := xmysql.BeginTx(t.Context(), message)
	if err != nil {
		t.Fatal(err)
	}
	defer xmysql.Rollback(tx)
	if _, err := listData(t, s).Heads.LockTx(t.Context(), tx, 1); err != nil {
		t.Fatal(err)
	}
	if err := listData(t, s).Messages.CreateTx(t.Context(), tx, &po.Message{ConvId: 1, ConvType: 2, MsgSeq: 1, SrvMsgId: 1, SenderUid: 7, MsgType: 1, Body: "hello", UnreadMode: 1, SrvTs: 100, ChangeSeq: 1}); err != nil {
		t.Fatal(err)
	}
	if err := listData(t, s).Heads.AdvanceTx(t.Context(), tx, &po.MessageCommitHead{ConvId: 1, MsgSeq: 1, TotalMsgCount: 1, PreviewMsgSeq: 1, PreviewVisibleFromSeq: 1, PreviewSrvTs: 100}, 1); err != nil {
		t.Fatal(err)
	}
	if err := listData(t, s).MessageIndex.Pending.EnqueueTx(t.Context(), tx, 0, 1); err != nil {
		t.Fatal(err)
	}
	if err := xmysql.Commit(tx); err != nil {
		t.Fatal(err)
	}
	changed := syncPage(&pb.SyncReq{Limit: 50, SyncToken: baseline.SyncToken})
	if len(changed.Items) != 1 || changed.Items[0].Conversation.ConvId != 1 || changed.Items[0].UnreadCount != 1 {
		t.Fatalf("shared change: %v", changed)
	}
	if err := chat.Table("user_conversation").Select("SUM(state_ver)").Scan(&personalAfter).Error; err != nil {
		t.Fatal(err)
	}
	if personalBefore != personalAfter {
		t.Fatalf("shared message fanned out: %d -> %d", personalBefore, personalAfter)
	}
	// Another member independently observes the same shared head.
	member, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 100001})
	if err != nil || len(member.GetData().GetChangedIds()) != 1 {
		t.Fatalf("member shared index: %v %v", member, err)
	}

	// Shared metadata and zero-valued personal settings each advance their own version.
	tx, err = xmysql.BeginTx(t.Context(), chat)
	if err != nil {
		t.Fatal(err)
	}
	defer xmysql.Rollback(tx)
	if err := s.conversations.UpdateTx(t.Context(), tx, 1, map[string]any{"conv_name": "renamed"}); err != nil {
		t.Fatal(err)
	}
	if err := xmysql.Commit(tx); err != nil {
		t.Fatal(err)
	}
	enqueueSyncChange(t, listData(t, s).ChatIndex, 0, 1)
	renamed := syncPage(&pb.SyncReq{SyncToken: changed.SyncToken})
	if len(renamed.Items) != 1 || renamed.Items[0].Conversation.ConvName != "renamed" {
		t.Fatalf("metadata change: %v", renamed)
	}
	if err := s.query.Users.SetState(t.Context(), 42, 1, map[string]any{"unread_mark": 0}); err != nil {
		t.Fatal(err)
	}
	enqueueSyncChange(t, listData(t, s).ChatIndex, 42, 1)
	personalChanged := syncPage(&pb.SyncReq{SyncToken: renamed.SyncToken})
	if len(personalChanged.Items) != 1 {
		t.Fatalf("personal change lost: %v", personalChanged)
	}

	tx, err = xmysql.BeginTx(t.Context(), chat)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.conversations.UpdateTx(t.Context(), tx, 1, map[string]any{"conv_name": "rolled back"}); err != nil {
		t.Fatal(err)
	}
	if err := xmysql.Rollback(tx); err != nil {
		t.Fatal(err)
	}
	rolledBack := syncPage(&pb.SyncReq{SyncToken: personalChanged.SyncToken})
	if len(rolledBack.Items) != 0 || rolledBack.SyncToken != personalChanged.SyncToken {
		t.Fatalf("rolled-back version published: %v", rolledBack)
	}
	t.Logf("10000 conversations, 10000-member group: unchanged=%s, SQL=%d, metadata/body/member reads=0; 21 pages (50 then 500); shared message changed 0 personal rows", elapsed, queryCount.Load())
}
