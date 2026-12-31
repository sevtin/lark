package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"lark/domain/cache"
	pb "lark/pkg/proto/pb_conversation"
)

func TestSyncPagesTwentyThousandConversations(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	execSQL := func(sql string) {
		t.Helper()
		if err := chat.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	for start := 1; start <= 20000; start += 1000 {
		convs, members, personal, friends := []string{}, []string{}, []string{}, []string{}
		for id := start; id < start+1000; id++ {
			convs = append(convs, fmt.Sprintf("(%d,42,1)", id))
			members = append(members, fmt.Sprintf("(%d,42)", id))
			personal = append(personal, fmt.Sprintf("(42,%d,1)", id))
			friends = append(friends, fmt.Sprintf("(%d,42,%d,%d)", id, id+100000, id))
		}
		execSQL("INSERT INTO conversation(conv_id,creator_uid,conv_type) VALUES" + strings.Join(convs, ","))
		execSQL("INSERT INTO conversation_member(conv_id,member_uid) VALUES" + strings.Join(members, ","))
		execSQL("INSERT INTO user_conversation(uid,conv_id,conv_type) VALUES" + strings.Join(personal, ","))
		execSQL("INSERT INTO friend(relation_id,uid,friend_uid,conv_id) VALUES" + strings.Join(friends, ","))
	}
	start := time.Now()
	first, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, Limit: 50})
	if err != nil || !first.GetData().GetFull() || len(first.Data.ChangedIds) != 50 || !first.Data.HasMore {
		t.Fatalf("first full page: %v %v", first, err)
	}
	firstElapsed := time.Since(start)
	token := first.Data.SyncToken
	cursor := first.Data.NextCursor
	seen := map[string]bool{}
	apply := func(data *pb.SyncData) {
		t.Helper()
		for _, id := range data.ChangedIds {
			if seen[id] {
				t.Fatalf("duplicate full ID %s", id)
			}
			seen[id] = true
		}
	}
	apply(first.Data)
	// A restarted caller can retry the same cursor; there is no two-minute ID-list snapshot.
	retry, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, Cursor: cursor, Limit: 500})
	if err != nil || retry.Code != 0 || len(retry.Data.ChangedIds) != 500 {
		t.Fatalf("resume: %v %v", retry, err)
	}
	foreign, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 43, Cursor: cursor})
	if err != nil || foreign.Code != 3409 {
		t.Fatalf("cross-user cursor: %v %v", foreign, err)
	}
	pages := 1
	for cursor != "" {
		resp, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, Cursor: cursor, Limit: 500})
		if err != nil || resp.Code != 0 || resp.Data.SyncToken != token || len(resp.Data.ChangedIds) > 500 {
			t.Fatalf("full page: %v %v", resp, err)
		}
		apply(resp.Data)
		pages++
		cursor = resp.Data.NextCursor
		if pages > 50 {
			t.Fatal("full pagination did not terminate")
		}
	}
	if len(seen) != 20000 || pages != 41 {
		t.Fatalf("coverage: %d IDs, %d pages", len(seen), pages)
	}
	// Empty synchronization reads compact baselines, regardless of the number of unread rows.
	unchanged, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, SyncToken: token})
	if err != nil || unchanged.Data.Full || unchanged.Data.HasMore || len(unchanged.Data.ChangedIds) != 0 || unchanged.Data.SyncToken != token {
		t.Fatalf("unchanged: %v %v", unchanged, err)
	}
	// More than 5000 foreign shared changes must neither leak nor force a full resync.
	for _, db := range []struct {
		name    string
		message bool
	}{{"chat", false}, {"message", true}} {
		for start := 30000; start < 37000; start += 1000 {
			values := []string{}
			for id := start; id < start+1000; id++ {
				values = append(values, fmt.Sprintf("(0,%d)", id))
			}
			sql := "INSERT INTO conversation_sync_pending(uid,conv_id) VALUES" + strings.Join(values, ",")
			if db.message {
				if err := message.Exec(sql).Error; err != nil {
					t.Fatal(err)
				}
			} else {
				execSQL(sql)
			}
		}
	}
	enqueueSyncChange(t, listData(t, s).ChatIndex, 0, 1)
	enqueueSyncChange(t, listData(t, s).ChatIndex, 42, 1)
	enqueueSyncChange(t, listData(t, s).MessageIndex, 42, 2)
	execSQL("UPDATE user_conversation SET removed_ts=1 WHERE uid=42 AND conv_id=3")
	enqueueSyncChange(t, listData(t, s).ChatIndex, 42, 3)
	drainSyncIndexes(t, s)
	changed, removed := map[string]bool{}, map[string]bool{}
	var nextToken string
	cursor = ""
	deltaPages := 0
	for {
		resp, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, SyncToken: token, Cursor: cursor, Limit: 500})
		if err != nil || resp.Code != 0 || resp.Data.Full {
			t.Fatalf("delta unexpectedly reset: %v %v", resp, err)
		}
		for _, id := range resp.Data.ChangedIds {
			changed[id] = true
		}
		for _, id := range resp.Data.RemovedIds {
			removed[id] = true
		}
		nextToken = resp.Data.SyncToken
		deltaPages++
		if !resp.Data.HasMore {
			break
		}
		if resp.Data.NextCursor == cursor || deltaPages > 10 {
			t.Fatal("filtered cursor did not advance")
		}
		cursor = resp.Data.NextCursor
	}
	if len(changed) != 2 || !changed["1"] || !changed["2"] || len(removed) != 1 || !removed["3"] {
		t.Fatalf("delta coverage: %v %v", changed, removed)
	}
	// A subsequent commit, including the same indexed row, is discovered in the next round.
	enqueueSyncChange(t, listData(t, s).ChatIndex, 0, 2)
	drainSyncIndexes(t, s)
	after, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, SyncToken: nextToken})
	if err != nil || len(after.Data.ChangedIds) != 1 || after.Data.ChangedIds[0] != strconv.Itoa(2) {
		t.Fatalf("later write: %v %v", after, err)
	}
	t.Logf("20000 friends + conversations: first50=%s; full=%s, pages=%d; 14000 unrelated shared changes filtered over %d delta pages without full reset", firstElapsed, time.Since(start), pages, deltaPages)
}

func TestSyncPagesDoNotLoseWritesDuringPagination(t *testing.T) {
	s, chat, _ := listIntegrationService(t)
	if err := chat.Exec(`INSERT INTO conversation(conv_id,creator_uid,conv_type) VALUES(1,42,1),(2,42,1),(3,42,1);
 INSERT INTO conversation_member(conv_id,member_uid) VALUES(1,42),(2,42),(3,42);
 INSERT INTO user_conversation(uid,conv_id,conv_type) VALUES(42,1,1),(42,2,1),(42,3,1);`).Error; err != nil {
		t.Fatal(err)
	}
	base, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	enqueueSyncChange(t, listData(t, s).ChatIndex, 0, 1)
	enqueueSyncChange(t, listData(t, s).ChatIndex, 0, 2)
	drainSyncIndexes(t, s)
	first, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, SyncToken: base.Data.SyncToken, Limit: 1})
	if err != nil || !first.Data.HasMore || len(first.Data.ChangedIds) != 1 || first.Data.ChangedIds[0] != "1" {
		t.Fatalf("first delta: %v %v", first, err)
	}
	// Row 2 moves beyond this round's fixed upper bound before it is read. Row 3 is new.
	enqueueSyncChange(t, listData(t, s).ChatIndex, 0, 2)
	enqueueSyncChange(t, listData(t, s).ChatIndex, 0, 3)
	drainSyncIndexes(t, s)
	cursor := first.Data.NextCursor
	for cursor != "" {
		page, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, Cursor: cursor, Limit: 500})
		if err != nil || page.Code != 0 || page.Data.SyncToken != first.Data.SyncToken {
			t.Fatalf("continuation: %v %v", page, err)
		}
		if len(page.Data.ChangedIds) != 0 {
			t.Fatalf("future revision escaped fixed window: %v", page)
		}
		cursor = page.Data.NextCursor
	}
	next, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, SyncToken: first.Data.SyncToken, Limit: 500})
	if err != nil || len(next.Data.ChangedIds) != 2 || next.Data.ChangedIds[0] != "2" || next.Data.ChangedIds[1] != "3" {
		t.Fatalf("concurrent changes lost: %v %v", next, err)
	}
	// Rebuilding the index invalidates existing page cursors instead of silently mixing epochs.
	if err := chat.Exec("UPDATE conversation_sync_clock SET state_id=UUID() WHERE id=1").Error; err != nil {
		t.Fatal(err)
	}
	stale, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, Cursor: first.Data.NextCursor})
	if err != nil || stale.Code != 3409 {
		t.Fatalf("mixed index epochs: %v %v", stale, err)
	}
}

// Model a baseline expiring while its later page checkpoint is still retained.
// Publishing through the real cache restores the missing token.
type interruptedSyncCache struct {
	cache.ConversationSyncCursorCache
	missingToken string
	missing      bool
	failPublish  bool
}

func (c *interruptedSyncCache) Read(ctx context.Context, uid int64, kind string, token string) (*cache.ConversationSyncCursor, error) {
	if c.missing && kind == "baseline" && token == c.missingToken {
		return nil, cache.ErrConversationCursorInvalid
	}
	return c.ConversationSyncCursorCache.Read(ctx, uid, kind, token)
}
func (c *interruptedSyncCache) Publish(ctx context.Context, uid int64, state *cache.ConversationSyncCursor, hasMore bool) (string, string, error) {
	if c.failPublish {
		return "", "", errors.New("checkpoint storage unavailable")
	}
	token, page, err := c.ConversationSyncCursorCache.Publish(ctx, uid, state, hasMore)
	if err == nil && token == c.missingToken {
		c.missing = false
	}
	return token, page, err
}
func TestSyncResumePublishesAUsableBaselineBeforeCompleting(t *testing.T) {
	s, chat, _ := listIntegrationService(t)
	if err := chat.Exec("INSERT INTO user_conversation(uid,conv_id,conv_type) VALUES(42,1,1),(42,2,1)").Error; err != nil {
		t.Fatal(err)
	}
	first, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, Limit: 1})
	if err != nil || first.Code != 0 || !first.Data.HasMore {
		t.Fatalf("initial page: %v %v", first, err)
	}
	interrupted := &interruptedSyncCache{ConversationSyncCursorCache: s.query.SyncCursors, missingToken: first.Data.SyncToken, missing: true, failPublish: true}
	s.query.SyncCursors = interrupted
	failed, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, Cursor: first.Data.NextCursor, Limit: 500})
	if err == nil || failed != nil {
		t.Fatalf("returned success without publishing baseline: %v %v", failed, err)
	}
	interrupted.failPublish = false
	last, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, Cursor: first.Data.NextCursor, Limit: 500})
	if err != nil || last.Code != 0 || last.Data.HasMore || last.Data.SyncToken != first.Data.SyncToken {
		t.Fatalf("resume failed: %v %v", last, err)
	}
	next, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, SyncToken: last.Data.SyncToken})
	if err != nil || next.Data.Full || next.Data.HasMore || len(next.Data.ChangedIds) != 0 || next.Data.SyncToken != last.Data.SyncToken {
		t.Fatalf("completion returned unusable baseline: %v %v", next, err)
	}
}
