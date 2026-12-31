package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"google.golang.org/grpc"
	"gorm.io/gorm"

	storetest "lark/apps/msg_store/testutil"
	"lark/pkg/common/xsnowflake"
	pb "lark/pkg/proto/pb_conversation"
	history "lark/pkg/proto/pb_history"
	mq "lark/pkg/proto/pb_mq"
	msg "lark/pkg/proto/pb_msg"
)

type measuredPreviewBatch struct {
	history.MessageQueryServiceClient
	batchCalls atomic.Int64
	scanCalls  atomic.Int64
}

func (q *measuredPreviewBatch) MessageMetadataBatch(ctx context.Context, req *history.MessageMetadataBatchReq, options ...grpc.CallOption) (*history.MessageMetadataBatchResp, error) {
	q.batchCalls.Add(1)
	return q.MessageQueryServiceClient.MessageMetadataBatch(ctx, req, options...)
}

func (q *measuredPreviewBatch) MessageMetadata(ctx context.Context, req *history.MessageMetadataReq, options ...grpc.CallOption) (*history.MessageMetadataResp, error) {
	q.scanCalls.Add(1)
	return q.MessageQueryServiceClient.MessageMetadata(ctx, req, options...)
}

func TestColdListBatchesPreviewQueriesAndReusesPreviewAfterRead(t *testing.T) {
	s, chat, db := listIntegrationService(t)
	const total = conversationScanBatchSize
	ids := seedPreviewPage(t, chat, db, total)
	var metadataQueries, deletionQueries atomic.Int64
	if err := db.Callback().Query().After("gorm:query").Register("test:batch-preview", func(db *gorm.DB) {
		query := db.Statement.SQL.String()
		if strings.Contains(query, "AS ref_deleted") {
			metadataQueries.Add(1)
		}
		if strings.Contains(query, "FROM `message_user_delete`") {
			deletionQueries.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	measured := &measuredPreviewBatch{MessageQueryServiceClient: s.query.History}
	s.query.History = measured
	list := func(want uint64) {
		t.Helper()
		resp, err := s.Details(t.Context(), &pb.DetailsReq{Uid: 42, ConvIds: ids})
		if err != nil || len(resp.GetData().GetItems()) != total {
			t.Fatalf("list: items=%d err=%v", len(resp.GetData().GetItems()), err)
		}
		for _, item := range resp.Data.Items {
			if item.UnreadCount != want || item.GetLast().GetMsgSeq() != 2 {
				t.Fatalf("unexpected preview or unread: %v", item)
			}
		}
	}
	list(2)
	if measured.batchCalls.Load() != 1 || measured.scanCalls.Load() != 0 || metadataQueries.Load() != 1 || deletionQueries.Load() != 0 {
		t.Fatalf("500 cold previews must use one candidate/deletion batch: rpc=%d scans=%d metadata=%d deletions=%d",
			measured.batchCalls.Load(), measured.scanCalls.Load(), metadataQueries.Load(), deletionQueries.Load())
	}
	if err := db.Exec("INSERT INTO message_read_state(conv_id,uid,read_seq,msg_count,state_ver) SELECT conv_id,42,1,1,1 FROM message_commit_head").Error; err != nil {
		t.Fatal(err)
	}
	list(1)
	if measured.batchCalls.Load() != 1 || metadataQueries.Load() != 1 || deletionQueries.Load() != 0 {
		t.Fatal("pure reads rebuilt cached previews")
	}
	// 真实消费事务验证个人删除确实推进事件版本，热预览必须失效。
	if err := xsnowflake.NewSnowflake(76); err != nil {
		t.Fatal(err)
	}
	w := storetest.NewStore(db)
	if err := w.Apply(t.Context(), &mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_Delete{Delete: &msg.DeleteReq{
		Uid: 42, ConvId: 1, MsgSeq: 2, RequestUuid: "00000000-0000-4000-8000-000000000001",
	}}}); err != nil {
		t.Fatal(err)
	}
	resp, err := s.Details(t.Context(), &pb.DetailsReq{Uid: 42, ConvIds: []uint64{1, 2}})
	if err != nil || len(resp.GetData().GetItems()) != 2 || resp.Data.Items[0].GetLast().GetMsgSeq() != 1 || resp.Data.Items[1].GetLast().GetMsgSeq() != 2 {
		t.Fatalf("deleted preview leaked or affected another conversation: %v %v", resp, err)
	}
	before := measured.batchCalls.Load()
	if err := db.Exec("UPDATE message_read_state SET read_seq=2,state_ver=state_ver+1 WHERE conv_id=1 AND uid=42").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.Details(t.Context(), &pb.DetailsReq{Uid: 42, ConvIds: []uint64{1}}); err != nil || measured.batchCalls.Load() != before {
		t.Fatalf("read after deletion rebuilt unchanged preview: %v", err)
	}
}

type changingCountBaseClient struct {
	history.MessageQueryServiceClient
	change func()
	once   sync.Once
}

func (c *changingCountBaseClient) MessageCountBases(ctx context.Context, req *history.MessageCountBasesReq, options ...grpc.CallOption) (*history.MessageCountBasesResp, error) {
	resp, err := c.MessageQueryServiceClient.MessageCountBases(ctx, req, options...)
	if err == nil {
		c.once.Do(c.change)
	}
	return resp, err
}

func TestUnreadTotalRevalidatesCountsWhenPreviewIsCached(t *testing.T) {
	s, chat, db := listIntegrationService(t)
	seedListOptimization(t, chat, db)
	if err := db.Exec(`INSERT INTO message(conv_id,msg_seq,srv_msg_id,sender_uid,msg_type,body,unread_mode,srv_ts,change_seq)
 VALUES(1,2,4,7,1,'new',1,200,2);
 UPDATE message_commit_head SET msg_seq=2,event_seq=2,total_msg_count=2,
 preview_msg_seq=2,preview_visible_from_seq=2,preview_srv_ts=200 WHERE conv_id=1;`).Error; err != nil {
		t.Fatal(err)
	}
	if err := chat.Exec("UPDATE conversation_member SET clear_seq=1 WHERE conv_id=1 AND member_uid=42; UPDATE user_conversation SET clear_seq=1,state_ver=state_ver+1 WHERE conv_id=1 AND uid=42").Error; err != nil {
		t.Fatal(err)
	}
	// 预览热命中时不执行恢复的版本校验，未读的边界换算仍须独立核验。
	if _, err := s.Details(t.Context(), &pb.DetailsReq{Uid: 42, ConvIds: []uint64{1}}); err != nil {
		t.Fatal(err)
	}
	if err := xsnowflake.NewSnowflake(76); err != nil {
		t.Fatal(err)
	}
	w := storetest.NewStore(db)
	changed := false
	s.query.History = &changingCountBaseClient{MessageQueryServiceClient: s.query.History, change: func() {
		changed = true
		if err := w.Apply(t.Context(), &mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_Delete{Delete: &msg.DeleteReq{
			Uid: 42, ConvId: 1, MsgSeq: 2, RequestUuid: "00000000-0000-4000-8000-000000000002",
		}}}); err != nil {
			t.Error(err)
		}
	}}
	resp, err := s.UnreadCount(t.Context(), &pb.UnreadCountReq{Uid: 42})
	if err != nil || !changed || resp.GetData().GetUnreadCount() != 2 {
		t.Fatalf("boundary count mixed source versions: %v changed=%t err=%v", resp, changed, err)
	}
}

func seedPreviewPage(t *testing.T, chat, db *gorm.DB, total int) []uint64 {
	t.Helper()
	ids := make([]uint64, 0, total)
	var conversations, members, users, messages, heads []string
	for id := uint64(1); id <= uint64(total); id++ {
		ids = append(ids, id)
		conversations = append(conversations, fmt.Sprintf("(%d,42,2)", id))
		members = append(members, fmt.Sprintf("(%d,42)", id))
		users = append(users, fmt.Sprintf("(42,%d,2)", id))
		messages = append(messages, fmt.Sprintf("(%d,1,%d,7,1,'old',1,100,1),(%d,2,%d,7,1,'new',1,200,2)", id, id*2-1, id, id*2))
		heads = append(heads, fmt.Sprintf("(%d,2,2,2,2,2,200)", id))
	}
	for _, write := range []struct {
		db    *gorm.DB
		query string
	}{
		{chat, "INSERT INTO conversation(conv_id,creator_uid,conv_type) VALUES " + strings.Join(conversations, ",")},
		{chat, "INSERT INTO conversation_member(conv_id,member_uid) VALUES " + strings.Join(members, ",")},
		{chat, "INSERT INTO user_conversation(uid,conv_id,conv_type) VALUES " + strings.Join(users, ",")},
		{db, "INSERT INTO message(conv_id,msg_seq,srv_msg_id,sender_uid,msg_type,body,unread_mode,srv_ts,change_seq) VALUES " + strings.Join(messages, ",")},
		{db, "INSERT INTO message_commit_head(conv_id,msg_seq,event_seq,total_msg_count,preview_msg_seq,preview_visible_from_seq,preview_srv_ts) VALUES " + strings.Join(heads, ",")},
	} {
		if err := write.db.Exec(write.query).Error; err != nil {
			t.Fatal(err)
		}
	}

	return ids
}

func TestListPartitionedPage(t *testing.T) {
	s, chat, db := listIntegrationService(t)
	const pageSize = 50
	for _, ddl := range []string{
		"ALTER TABLE user_conversation PARTITION BY HASH(uid) PARTITIONS 4",
		"ALTER TABLE conversation_member PARTITION BY HASH(conv_id) PARTITIONS 4",
	} {
		if err := chat.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, ddl := range []string{
		"ALTER TABLE message_commit_head PARTITION BY HASH(conv_id) PARTITIONS 4",
		"ALTER TABLE message_read_state PARTITION BY HASH(conv_id) PARTITIONS 4",
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}
	ids := seedPreviewPage(t, chat, db, pageSize)
	var count atomic.Int64
	var mu sync.Mutex
	type statement struct {
		sql  string
		args []any
	}
	var personal []statement
	record := func(tx *gorm.DB) {
		count.Add(1)
		sql := tx.Statement.SQL.String()
		if strings.Contains(sql, "conversation_member") {
			t.Error("list read member partitions")
		}
		if strings.Contains(sql, "user_conversation") {
			mu.Lock()
			defer mu.Unlock()
			personal = append(personal, statement{sql, append([]any(nil), tx.Statement.Vars...)})
		}
	}
	for _, database := range []*gorm.DB{chat, db} {
		if err := database.Callback().Query().After("gorm:query").Register("test:list-page", record); err != nil {
			t.Fatal(err)
		}
		if err := database.Callback().Row().After("gorm:row").Register("test:list-page", record); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []int64{12, 3} {
		count.Store(0)
		resp, err := s.Details(t.Context(), &pb.DetailsReq{Uid: 42, ConvIds: ids})
		if err != nil || len(resp.GetData().GetItems()) != pageSize {
			t.Fatalf("partitioned page: %v, %d items", err, len(resp.GetData().GetItems()))
		}
		t.Logf("page of %d: %d SQL", pageSize, count.Load())
		if count.Load() != want {
			t.Fatalf("expected %d SQL", want)
		}
	}
	if len(personal) == 0 {
		t.Fatal("missing personal queries")
	}
	for _, statement := range personal {
		var plan struct{ Partitions string }
		if err := chat.Raw("EXPLAIN "+statement.sql, statement.args...).Scan(&plan).Error; err != nil {
			t.Fatal(err)
		}
		// 42 MOD 4 = 2，所有个人查询只访问该用户所在分区。
		if plan.Partitions != "p2" {
			t.Fatalf("partitions=%s: %s", plan.Partitions, statement.sql)
		}
	}
}
