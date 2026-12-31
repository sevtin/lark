package service

import (
	"slices"
	"testing"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	pb "lark/pkg/proto/pb_conversation"
)

func TestChatSyncCursorPreservesSameRevisionAndPersonalTombstones(t *testing.T) {
	s, chat, _ := listIntegrationService(t)
	if err := chat.Exec(`
		INSERT INTO user_conversation(uid,conv_id,removed_ts) VALUES (42,3,0),(42,4,1),(42,5,0);
		INSERT INTO conversation_sync_change(uid,conv_id,revision) VALUES
		(42,1,7),(0,3,8),(42,3,8),(0,4,8),(42,4,8),(99,4,8),(0,5,9),(42,6,10);
	`).Error; err != nil {
		t.Fatal(err)
	}
	// 从共享行的末尾续读，同版本同会话的个人行仍需返回。
	cursor := [3]uint64{8, 3, 0}
	for _, want := range [][3]uint64{{8, 3, 42}, {8, 4, 42}, {9, 5, 0}} {
		rows, err := s.query.ChatChanges.Page(t.Context(), 42, 7, 9, cursor[0], cursor[1], cursor[2], 1)
		if err != nil || len(rows) != 1 {
			t.Fatalf("after %v: %v, %v", cursor, rows, err)
		}
		cursor = [3]uint64{rows[0].Revision, rows[0].ConvId, rows[0].Uid}
		if cursor != want {
			t.Fatalf("got %v, want %v", cursor, want)
		}
	}
	rows, err := s.query.ChatChanges.Page(t.Context(), 42, 7, 9, cursor[0], cursor[1], cursor[2], 1)
	if err != nil || len(rows) != 0 {
		t.Fatalf("past fixed upper bound: %v, %v", rows, err)
	}
}

func TestMessageSyncCandidatePageMergesSharedAndPersonalPositions(t *testing.T) {
	s, _, message := listIntegrationService(t)
	changes := listData(t, s).MessageIndex.Changes
	tx, err := xmysql.BeginTx(t.Context(), message)
	if err != nil {
		t.Fatal(err)
	}
	defer xmysql.Rollback(tx)
	err = changes.UpsertTx(t.Context(), tx, []*po.ConversationSyncChange{
		{Uid: 0, ConvId: 2, Revision: 1},
		{Uid: 0, ConvId: 3, Revision: 2},
		{Uid: 42, ConvId: 3, Revision: 2},
		{Uid: 42, ConvId: 4, Revision: 2},
		{Uid: 0, ConvId: 5, Revision: 2},
		{Uid: 99, ConvId: 6, Revision: 2},
		{Uid: 42, ConvId: 1, Revision: 3},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := xmysql.Commit(tx); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		uid      uint64
		revision uint64
		convID   uint64
		owner    uint64
		want     [][2]uint64
	}{
		{name: "fixed baseline and page limit", uid: 42, want: [][2]uint64{{3, 0}, {3, 42}}},
		{name: "cursor after shared twin", uid: 42, revision: 2, convID: 3, want: [][2]uint64{{3, 42}, {4, 42}}},
		{name: "cursor after personal twin", uid: 42, revision: 2, convID: 3, owner: 42, want: [][2]uint64{{4, 42}, {5, 0}}},
		{name: "fixed upper bound and other users excluded", uid: 42, revision: 2, convID: 5},
		{name: "shared only", want: [][2]uint64{{3, 0}, {5, 0}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := changes.Page(t.Context(), tc.uid, 1, 2, tc.revision, tc.convID, tc.owner, 2)
			if err != nil {
				t.Fatal(err)
			}
			got := make([][2]uint64, 0, len(rows))
			for _, row := range rows {
				got = append(got, [2]uint64{row.ConvId, row.Uid})
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("page: %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSyncCandidatesDiscoverOnceAndMaterializeIDs(t *testing.T) {
	s, chat, _ := listIntegrationService(t)
	if err := chat.Exec(`INSERT INTO conversation(conv_id,creator_uid,conv_type) VALUES(1,42,1),(2,42,1),(3,99,1);
 INSERT INTO conversation_member(conv_id,member_uid) VALUES(1,42),(2,42),(3,99);
 INSERT INTO user_conversation(uid,conv_id,conv_type) VALUES(42,1,1),(42,2,1),(99,3,1);`).Error; err != nil {
		t.Fatal(err)
	}
	plan, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42})
	if err != nil || !plan.GetData().GetFull() || len(plan.Data.ChangedIds) != 2 {
		t.Fatalf("initial IDs: %v %v", plan, err)
	}
	// A detail call no longer advances sync state and always verifies its own membership.
	forged, err := s.Details(t.Context(), &pb.DetailsReq{Uid: 42, ConvIds: []uint64{3}})
	if err != nil || forged.Code != 0 || len(forged.Data.Items) != 0 || len(forged.Data.RemovedIds) != 1 {
		t.Fatalf("foreign details: %v %v", forged, err)
	}
	first, err := s.Details(t.Context(), &pb.DetailsReq{Uid: 42, ConvIds: []uint64{1, 2}})
	if err != nil || first.Code != 0 || len(first.Data.Items) != 2 {
		t.Fatalf("details: %v %v", first, err)
	}
	// Shared and personal sources collapse to one ID. Foreign shared changes never escape.
	for _, event := range []struct{ uid, id uint64 }{{0, 1}, {42, 1}, {0, 3}} {
		enqueueSyncChange(t, listData(t, s).ChatIndex, event.uid, event.id)
	}
	enqueueSyncChange(t, listData(t, s).MessageIndex, 0, 1)
	drainSyncIndexes(t, s)
	delta, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, SyncToken: plan.Data.SyncToken})
	if err != nil || delta.Data.Full || !slices.Equal(delta.Data.ChangedIds, []string{"1"}) {
		t.Fatalf("deduplicated delta: %v %v", delta, err)
	}
	page, err := s.Details(t.Context(), &pb.DetailsReq{Uid: 42, ConvIds: []uint64{1}})
	if err != nil || page.Code != 0 {
		t.Fatalf("delta details: %v %v", page, err)
	}
	if err := chat.Exec("DELETE FROM user_conversation WHERE uid=42 AND conv_id=2").Error; err != nil {
		t.Fatal(err)
	}
	enqueueSyncChange(t, listData(t, s).ChatIndex, 42, 2)
	drainSyncIndexes(t, s)
	removed, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, SyncToken: delta.Data.SyncToken})
	if err != nil || len(removed.Data.ChangedIds) != 0 || !slices.Equal(removed.Data.RemovedIds, []string{"2"}) {
		t.Fatalf("removed: %v %v", removed, err)
	}
}

func TestSyncIndexPublishesCommittedCoalescedChanges(t *testing.T) {
	s, chat, _ := listIntegrationService(t)
	index := listData(t, s).ChatIndex
	tx, err := xmysql.BeginTx(t.Context(), chat)
	if err != nil {
		t.Fatal(err)
	}
	defer xmysql.Rollback(tx)
	for range 3 {
		if err := index.Pending.EnqueueTx(t.Context(), tx, 0, 7); err != nil {
			t.Fatal(err)
		}
	}
	// Uncommitted source intent must not affect a read watermark.
	before, err := index.Clock.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if before.Revision != 0 {
		t.Fatal("uncommitted index position advanced")
	}
	if err := xmysql.Commit(tx); err != nil {
		t.Fatal(err)
	}
	if n, err := index.Project(t.Context()); err != nil || n != 1 {
		t.Fatalf("coalescing: %d %v", n, err)
	}
	position, err := index.Clock.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	rows, err := index.Changes.Page(t.Context(), 42, 0, position.Revision, 0, 0, 0, 10)
	if err != nil || len(rows) != 1 || rows[0].ConvId != 7 {
		t.Fatalf("published: %v %v", rows, err)
	}
	tx, err = xmysql.BeginTx(t.Context(), chat)
	if err != nil {
		t.Fatal(err)
	}
	if err := index.Pending.EnqueueTx(t.Context(), tx, 0, 8); err != nil {
		t.Fatal(err)
	}
	if err := xmysql.Rollback(tx); err != nil {
		t.Fatal(err)
	}
	if n, err := index.Project(t.Context()); err != nil || n != 0 {
		t.Fatalf("rollback leaked: %d %v", n, err)
	}
	// A later commit for the same conversation receives a new committed index revision.
	enqueueSyncChange(t, index, 0, 7)
	drainSyncIndexes(t, s)
	next, err := index.Clock.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	rows, err = index.Changes.Page(t.Context(), 42, position.Revision, next.Revision, 0, 0, 0, 10)
	if err != nil || len(rows) != 1 || rows[0].ConvId != 7 || next.Revision <= position.Revision {
		t.Fatalf("later change lost: %v %v", rows, err)
	}
}
