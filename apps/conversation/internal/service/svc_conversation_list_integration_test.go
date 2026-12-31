package service

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	driver "github.com/go-sql-driver/mysql"
	mysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"lark/apps/history/testutil"
	"lark/domain/cache"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xredis"
	"lark/pkg/conf"
	"lark/pkg/convsync"
	pb "lark/pkg/proto/pb_conversation"
)

// Integration fixtures use random databases and a private Redis process; runtime IO remains in domain.
func listIntegrationService(t *testing.T) (*conversationService, *gorm.DB, *gorm.DB) {
	t.Helper()
	dsn := os.Getenv("SWALLOW_LIST_TEST_DSN")
	if dsn == "" {
		t.Skip("set SWALLOW_LIST_TEST_DSN for disposable MySQL integration databases")
	}
	config, err := driver.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.MultiStatements = true
	admin, err := sql.Open("mysql", config.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	prefix := fmt.Sprintf("sw_list_%d", time.Now().UnixNano())
	chatDB, messageDB := prefix+"_chat", prefix+"_message"
	t.Cleanup(func() {
		_, _ = admin.Exec("DROP DATABASE IF EXISTS `" + chatDB + "`; DROP DATABASE IF EXISTS `" + messageDB + "`")
	})
	for _, name := range []string{"schema_conversation.sql", "schema_friend.sql", "schema_message.sql", "schema_message_relation.sql"} {
		raw, err := os.ReadFile(filepath.Join("../../../../scripts/mysql", name))
		if err != nil {
			t.Fatal(err)
		}
		script := string(raw)
		for original, target := range map[string]string{"chat": chatDB, "message": messageDB} {
			script = strings.ReplaceAll(script, "CREATE DATABASE IF NOT EXISTS `"+original+"`", "CREATE DATABASE IF NOT EXISTS `"+target+"`")
			script = strings.ReplaceAll(script, "USE `"+original+"`", "USE `"+target+"`")
		}
		if _, err := admin.Exec(script); err != nil {
			t.Fatal(err)
		}
	}
	open := func(name string) *gorm.DB {
		clone := *config
		clone.DBName = name
		db, err := gorm.Open(mysql.Open(clone.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatal(err)
		}
		pool, _ := db.DB()
		pool.SetMaxOpenConns(20)
		pool.SetMaxIdleConns(10)
		t.Cleanup(func() { pool.Close() })
		return db
	}
	chat, message := open(chatDB), open(messageDB)
	for _, db := range []*gorm.DB{chat, message} {
		if err := db.Exec("INSERT INTO service_state(id,epoch,schema_ver) VALUES(1,'test',17)").Error; err != nil {
			t.Fatal(err)
		}
	}
	binary, err := exec.LookPath("redis-server")
	if err != nil {
		t.Fatal("redis-server required for explicit list integration test")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	process := exec.Command(binary, "--bind", "127.0.0.1", "--port", fmt.Sprint(port), "--save", "", "--appendonly", "no", "--dir", t.TempDir())
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Process.Kill(); _ = process.Wait() })
	var redis *xredis.Client
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		redis, err = xredis.NewClient(context.Background(), &conf.Redis{Single: true, Address: []string{fmt.Sprintf("127.0.0.1:%d", port)}, Prefix: prefix + ":"})
		if err == nil {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { redis.Close() })
	data := listIntegrationData{
		MessageIndex: convsync.NewIndex(message),
		Readers:      repo.NewMessageReadStateRepository(message),
		ChatIndex:    convsync.NewIndex(chat),
		MessageQueryDependencies: testutil.MessageQueryDependencies{
			Clock:    repo.NewConversationSyncClockRepository(message),
			Changes:  repo.NewConversationSyncChangeRepository(message),
			Messages: repo.NewMessageRepository(message),
			Rules:    repo.NewMessageUserRuleRepository(message),
			Deletes:  repo.NewMessageUserDeleteRepository(message),
			Heads:    repo.NewMessageCommitHeadRepository(message),
			Previews: query.NewMessagePreviewQuery(message),
			State:    repo.NewServiceStateRepository(message),
		},
	}
	data.MessageQueryDependencies.Counts = query.NewMessageCountQuery(message)
	s := &conversationService{
		conversations: repo.NewConversationRepository(chat),
		members:       repo.NewConversationMemberRepository(chat),
		query: QueryDependencies{
			State:         repo.NewServiceStateRepository(chat),
			DB:            chat,
			Pending:       repo.NewConversationSyncPendingRepository(chat),
			Clock:         data.ChatIndex.Clock,
			History:       testutil.NewMessageQueryClient(t, data.MessageQueryDependencies),
			Users:         repo.NewUserConversationRepository(chat),
			SyncCursors:   cache.NewConversationSyncCursorCache(redis),
			ChatChanges:   query.NewConversationSyncQuery(chat),
			Projections:   cache.NewConversationProjectionCache(redis),
			Lists:         cache.NewConversationListCache(redis),
			ActivityPages: cache.NewConversationActivityPageCache(redis),
		},
	}
	listFixtures.Store(s, data)
	t.Cleanup(func() { listFixtures.Delete(s) })
	return s, chat, message
}

func TestListProjectionIntegration(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	execSQL := func(db *gorm.DB, text string) {
		t.Helper()
		if err := db.Exec(text).Error; err != nil {
			t.Fatal(err)
		}
	}
	execSQL(chat, `INSERT INTO conversation(conv_id,creator_uid,conv_type,member_count,member_ver) VALUES(1,42,2,2,1),(2,42,2,2,1);
 INSERT INTO conversation_member(conv_id,member_uid,member_ver) VALUES(1,42,1),(2,42,1);
 INSERT INTO user_conversation(uid,conv_id,conv_type,state_ver) VALUES(42,1,2,1),(42,2,2,1);`)
	execSQL(message, `INSERT INTO message(conv_id,msg_seq,srv_msg_id,sender_uid,msg_type,body,visibility_scope,unread_mode,status,srv_ts,ref_seq,change_seq) VALUES
 (1,1,1,7,1,'one',0,1,0,100,0,1),(1,2,2,42,1,'own',0,1,0,200,0,2),
 (1,3,3,7,1,'private',1,1,0,300,0,3),(1,4,4,7,1,'selected',0,2,0,400,0,4),
 (1,5,5,7,1,'deleted',0,1,0,500,0,5),(1,6,6,7,1,'',0,1,1,600,0,6),
 (1,7,7,7,1,'latest',0,0,0,700,0,7),(1,8,8,7,11,'recall',0,0,0,800,6,8);
 INSERT INTO message_commit_head(conv_id,msg_seq,event_seq,total_msg_count,preview_msg_seq,preview_visible_from_seq,preview_srv_ts)
 VALUES(1,8,8,3,7,7,700);
 INSERT INTO message_read_state(conv_id,uid,msg_count) VALUES(1,42,1);
 INSERT INTO message_user_rule(conv_id,msg_seq,uid,is_unread_target) VALUES(1,3,99,0),(1,4,42,1);
 INSERT INTO message_user_delete(conv_id,uid,msg_seq) VALUES(1,42,5);`)
	var bodyQueries, historyQueries atomic.Int64
	var reading atomic.Bool
	if err := message.Callback().Query().After("gorm:query").Register("test:list:queries", func(db *gorm.DB) {
		if _, transactional := db.Statement.ConnPool.(gorm.TxCommitter); reading.Load() && transactional {
			t.Error("list query opened a transaction")
		}
		query := db.Statement.SQL.String()
		if strings.Contains(query, ",body,") || strings.Contains(query, " AS body,") {
			bodyQueries.Add(1)
		}
		if strings.Contains(query, "sender_uid,visibility_scope,unread_mode,status,srv_ts") {
			historyQueries.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	list := func(req *pb.SyncReq) *materializedSyncPage {
		t.Helper()
		drainSyncIndexes(t, s)
		reading.Store(true)
		defer reading.Store(false)
		req.Uid = 42
		return syncAndMaterialize(t, s, req)
	}
	first := list(&pb.SyncReq{Limit: 1})
	if len(first.Items) != 1 || first.Items[0].Conversation.ConvId != 1 || !first.HasMore {
		t.Fatalf("first page: %v", first)
	}
	last := list(&pb.SyncReq{Cursor: first.NextCursor, Limit: 500})
	if last.HasMore || len(last.Items) != 1 || last.Items[0].Conversation.ConvId != 2 {
		t.Fatalf("last page: %+v", last)
	}
	if first.Items[0].GetLast().GetMsgSeq() != 7 || first.Items[0].UnreadCount != 2 {
		t.Fatalf("policy/counts: %v", first.Items[0])
	}
	if bodyQueries.Load() != 1 {
		t.Fatalf("body queried outside the nonempty page: %d", bodyQueries.Load())
	}
	beforeBodies, beforeHistory := bodyQueries.Load(), historyQueries.Load()
	unchanged := list(&pb.SyncReq{SyncToken: last.SyncToken, Limit: 50})
	if unchanged.Full || len(unchanged.Items) != 0 || bodyQueries.Load() != beforeBodies || historyQueries.Load() != beforeHistory {
		t.Fatalf("unchanged read history/body: %v", unchanged)
	}
	// Personal deletion changes the projection even without advancing the shared commit head.
	execSQL(message, "INSERT INTO message_user_delete(conv_id,uid,msg_seq) VALUES(1,42,7)")
	advancePersonalMessageVersion(t, s, message, 1, 42)
	deleted := list(&pb.SyncReq{SyncToken: unchanged.SyncToken, Limit: 50})
	if len(deleted.Items) != 1 || deleted.Items[0].Last.MsgSeq != 8 || deleted.Items[0].UnreadCount != 2 {
		t.Fatalf("personal delete: %v", deleted)
	}
	execSQL(message, "INSERT INTO message_user_delete(conv_id,uid,msg_seq) VALUES(1,42,6)")
	advancePersonalMessageVersion(t, s, message, 1, 42)
	deletedOrigin := list(&pb.SyncReq{SyncToken: deleted.SyncToken, Limit: 50})
	if len(deletedOrigin.Items) != 1 || deletedOrigin.Items[0].Last.MsgSeq != 4 {
		t.Fatalf("deleted recall origin: %v", deletedOrigin)
	}
	execSQL(message, "INSERT INTO message_read_state(conv_id,uid,read_seq,state_ver) VALUES(1,42,5,1) ON DUPLICATE KEY UPDATE read_seq=5,msg_count=3,state_ver=state_ver+1")
	enqueueSyncChange(t, listData(t, s).MessageIndex, 42, 1)
	read := list(&pb.SyncReq{SyncToken: deletedOrigin.SyncToken, Limit: 50})
	if len(read.Items) != 1 || read.Items[0].UnreadCount != 0 {
		t.Fatalf("mark read: %v", read)
	}
	execSQL(chat, "UPDATE conversation_member SET member_status=2 WHERE conv_id=1 AND member_uid=42; UPDATE user_conversation SET member_status=2,removed_ts=1,state_ver=state_ver+1 WHERE conv_id=1 AND uid=42")
	enqueueSyncChange(t, listData(t, s).ChatIndex, 42, 1)
	removed := list(&pb.SyncReq{SyncToken: read.SyncToken, Limit: 50})
	if len(removed.Items) != 0 || len(removed.RemovedIDs) != 1 || removed.RemovedIDs[0] != "1" {
		t.Fatalf("membership removal: %v", removed)
	}
	// Expired/lost projection data is recovered from SQL; it is never used as authorization.
	execSQL(chat, "UPDATE conversation_member SET member_status=0,min_visible_seq=7,member_ver=2 WHERE conv_id=1 AND member_uid=42; UPDATE user_conversation SET member_status=0,removed_ts=0,min_visible_seq=7,state_ver=state_ver+1 WHERE conv_id=1 AND uid=42")
	enqueueSyncChange(t, listData(t, s).ChatIndex, 42, 1)
	restored := list(&pb.SyncReq{SyncToken: removed.SyncToken, Limit: 50})
	if len(restored.Items) != 1 || restored.Items[0].Last != nil || restored.Items[0].UnreadCount != 0 {
		t.Fatalf("restored boundary: %v", restored)
	}
	// A new relationship and removal are independently represented by upserts/tombstones.
	execSQL(chat, `INSERT INTO conversation(conv_id,creator_uid,conv_type) VALUES(3,42,2);
 INSERT INTO conversation_member(conv_id,member_uid) VALUES(3,42);
 INSERT INTO user_conversation(uid,conv_id,conv_type) VALUES(42,3,2);
 UPDATE user_conversation SET removed_ts=1 WHERE uid=42 AND conv_id=2;`)
	enqueueSyncChange(t, listData(t, s).ChatIndex, 42, 2)
	enqueueSyncChange(t, listData(t, s).ChatIndex, 42, 3)
	changed := list(&pb.SyncReq{SyncToken: restored.SyncToken, Limit: 50})
	if len(changed.Items) != 1 || changed.Items[0].Conversation.ConvId != 3 || len(changed.RemovedIDs) != 1 || changed.RemovedIDs[0] != "2" {
		t.Fatalf("add/remove: %v", changed)
	}
	t.Logf("body queries=%d metadata queries=%d; unchanged round read neither", bodyQueries.Load(), historyQueries.Load())

}

func TestListProjectionWorkIsBoundedByPages(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	conversations, members, personal, heads := []string{}, []string{}, []string{}, []string{}
	messages := make([]string, 0, 10000)
	for id := 1; id <= 100; id++ {
		conversations = append(conversations, fmt.Sprintf("(%d,42,2)", id))
		members = append(members, fmt.Sprintf("(%d,42)", id))
		personal = append(personal, fmt.Sprintf("(42,%d,2)", id))
		heads = append(heads, fmt.Sprintf("(%d,100,100,100,100,100,100)", id))
		for seq := 1; seq <= 100; seq++ {
			messages = append(messages, fmt.Sprintf("(%d,%d,%d,7,1,'message',1,%d)", id, seq, id*1000+seq, seq))
		}
	}
	for _, entry := range []struct {
		db  *gorm.DB
		sql string
	}{
		{chat, "INSERT INTO conversation(conv_id,creator_uid,conv_type) VALUES " + strings.Join(conversations, ",")},
		{chat, "INSERT INTO conversation_member(conv_id,member_uid) VALUES " + strings.Join(members, ",")},
		{chat, "INSERT INTO user_conversation(uid,conv_id,conv_type) VALUES " + strings.Join(personal, ",")},
		{message, "INSERT INTO message_commit_head(conv_id,msg_seq,event_seq,total_msg_count,preview_msg_seq,preview_visible_from_seq,preview_srv_ts) VALUES " + strings.Join(heads, ",")},
		{message, "INSERT INTO message(conv_id,msg_seq,srv_msg_id,sender_uid,msg_type,body,unread_mode,srv_ts) VALUES " + strings.Join(messages, ",")},
	} {
		if err := entry.db.Exec(entry.sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	var bodyQueries, historyQueries, previewRows atomic.Int64

	if err := message.Callback().Query().After("gorm:query").Register("test:list:work", func(db *gorm.DB) {
		text := db.Statement.SQL.String()
		if strings.Contains(text, ",body,") || strings.Contains(text, " AS body,") {
			bodyQueries.Add(1)
		}
		if strings.Contains(text, "AS ref_deleted") {
			previewRows.Add(db.RowsAffected)
		}
		if strings.Contains(text, "ORDER BY msg_seq DESC") {
			historyQueries.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	first := syncAndMaterialize(t, s, &pb.SyncReq{Uid: 42, Limit: 50})
	if len(first.Items) != 50 || !first.HasMore {
		t.Fatalf("cold first page: %v", first)
	}
	last := syncAndMaterialize(t, s, &pb.SyncReq{Uid: 42, Limit: 500, Cursor: first.NextCursor})
	var total uint64
	for _, item := range append(first.Items, last.Items...) {
		total += item.UnreadCount
	}
	if len(last.Items) != 50 || last.HasMore || total != 10000 {
		t.Fatalf("cold second page: %v, total unread %d", last, total)
	}
	cold := time.Since(start)
	if bodyQueries.Load() != 2 || historyQueries.Load() != 0 || previewRows.Load() != 100 {
		t.Fatalf("page work grew per-message: bodies=%d history-pages=%d preview rows=%d", bodyQueries.Load(), historyQueries.Load(), previewRows.Load())
	}
	start = time.Now()
	unchanged := syncAndMaterialize(t, s, &pb.SyncReq{Uid: 42, SyncToken: last.SyncToken, Limit: 50})
	if len(unchanged.Items) != 0 || bodyQueries.Load() != 2 || historyQueries.Load() != 0 || previewRows.Load() != 100 {
		t.Fatalf("unchanged scanned history: %v", unchanged)
	}
	delta := time.Since(start)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			response, err := s.List(t.Context(), &pb.ListReq{Uid: 42, Limit: 50})
			if err != nil || response.Code != 0 || len(response.Data.Items) != 50 {
				t.Errorf("concurrent warm list: %v %v", response, err)
			}
		})
	}
	wg.Wait()
	if historyQueries.Load() != 0 || previewRows.Load() != 100 {
		t.Fatalf("warm page rebuilt unread history: %d", historyQueries.Load())
	}
	t.Logf("100 conversations x100 messages: cold 50/500 round=%s, unchanged=%s; cold body SELECTs=2, preview rows=%d; warm history reads=0", cold, delta, previewRows.Load())
}

func TestListDetailsCacheValidatesCurrentSources(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	execSQL := func(db *gorm.DB, query string) {
		t.Helper()
		if err := db.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	execSQL(chat, `INSERT INTO conversation(conv_id,creator_uid,conv_type,conv_name) VALUES(1,42,2,'before');
 INSERT INTO conversation_member(conv_id,member_uid) VALUES(1,42);
 INSERT INTO user_conversation(uid,conv_id,conv_type) VALUES(42,1,2);`)
	execSQL(message, `INSERT INTO message(conv_id,msg_seq,srv_msg_id,sender_uid,msg_type,body,unread_mode,srv_ts,change_seq,source,sender_name,sender_avatar)
 VALUES(1,1,1,7,1,'original',1,100,1,1,'发送者','avatar.png');
 INSERT INTO message_commit_head(conv_id,msg_seq,event_seq,total_msg_count,preview_msg_seq,preview_visible_from_seq,preview_srv_ts)
 VALUES(1,1,1,1,1,1,100);`)
	var bodies, history atomic.Int64
	if err := message.Callback().Query().After("gorm:query").Register("test:list:details", func(db *gorm.DB) {
		query := db.Statement.SQL.String()
		if strings.Contains(query, ",body,") || strings.Contains(query, " AS body,") {
			bodies.Add(1)
		}
		if strings.Contains(query, "ORDER BY msg_seq DESC") {
			history.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	list := func(uid int64) *pb.DetailsData {
		t.Helper()
		resp, err := s.Details(t.Context(), &pb.DetailsReq{Uid: uid, ConvIds: []uint64{1}})
		if err != nil || resp.Code != 0 {
			t.Fatalf("list: %v %v", resp, err)
		}
		return resp.Data
	}
	checkPreview := func(body string, changeSeq uint64) {
		t.Helper()
		data := list(42)
		if len(data.Items) != 1 || data.Items[0].UnreadCount != 1 {
			t.Fatalf("unexpected list details: %v", data)
		}
		last := data.Items[0].Last
		if last == nil || string(last.Body) != body || last.ChangeSeq != changeSeq ||
			last.Source != 1 || last.SenderUid != 7 || last.SenderName != "发送者" || last.SenderAvatar != "avatar.png" {
			t.Fatalf("unexpected preview: %v", last)
		}
	}
	checkPreview("original", 1)
	beforeBodies, beforeHistory := bodies.Load(), history.Load()
	checkPreview("original", 1)
	if bodies.Load() != beforeBodies || history.Load() != beforeHistory {
		t.Fatal("warm details read body/history")
	}
	if data := list(43); len(data.Items) != 0 || len(data.RemovedIds) != 1 {
		t.Fatalf("cache granted another user access: %v", data)
	}
	execSQL(chat, "UPDATE conversation SET conv_name='after',sync_ver=sync_ver+1 WHERE conv_id=1; UPDATE user_conversation SET unread_mark=1,state_ver=state_ver+1 WHERE uid=42 AND conv_id=1")
	if data := list(42); data.Items[0].Conversation.ConvName != "after" || data.Items[0].Settings.UnreadMark != 1 {
		t.Fatalf("metadata/settings cache stale: %v", data)
	}
	execSQL(message, "UPDATE message SET body='edited',change_seq=2 WHERE conv_id=1 AND msg_seq=1; UPDATE message_commit_head SET event_seq=2 WHERE conv_id=1")
	checkPreview("edited", 2)
	execSQL(chat, "UPDATE conversation_member SET member_status=2 WHERE conv_id=1 AND member_uid=42; UPDATE user_conversation SET member_status=2,removed_ts=1,state_ver=state_ver+1 WHERE conv_id=1 AND uid=42")
	if data := list(42); len(data.Items) != 0 || len(data.RemovedIds) != 1 {
		t.Fatalf("cached details survived membership revocation: %v", data)
	}
	execSQL(chat, "UPDATE conversation_member SET member_status=0,min_visible_seq=2 WHERE conv_id=1 AND member_uid=42; UPDATE user_conversation SET member_status=0,removed_ts=0,min_visible_seq=2,state_ver=state_ver+1 WHERE conv_id=1 AND uid=42")
	if data := list(42); len(data.Items) != 1 || data.Items[0].Last != nil || data.Items[0].UnreadCount != 0 {
		t.Fatalf("cached body ignored current history boundary: %v", data)
	}
}

func advancePersonalMessageVersion(t *testing.T, s *conversationService, db *gorm.DB, convID uint64, uid uint64) {
	t.Helper()
	tx, err := xmysql.BeginTx(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer xmysql.Rollback(tx)
	if err := listData(t, s).MessageIndex.Pending.EnqueueTx(t.Context(), tx, uid, convID); err != nil {
		t.Fatal(err)
	}
	if err := listData(t, s).Readers.RecordDeleteTx(t.Context(), tx, convID, uid, 1, false); err != nil {
		t.Fatal(err)
	}
	// 与msg_store.recordChanges一致：个人删除与共享事件水位同事务提交。
	if err := tx.Exec("UPDATE message_commit_head SET event_seq=event_seq+1 WHERE conv_id=?", convID).Error; err != nil {
		t.Fatal(err)
	}
	if err := xmysql.Commit(tx); err != nil {
		t.Fatal(err)
	}
}

func enqueueSyncChange(t *testing.T, index *convsync.Index, uid uint64, convID uint64) {
	t.Helper()
	tx, err := xmysql.BeginTx(t.Context(), index.DB)
	if err != nil {
		t.Fatal(err)
	}
	defer xmysql.Rollback(tx)
	if err := index.Pending.EnqueueTx(t.Context(), tx, uid, convID); err != nil {
		t.Fatal(err)
	}
	if err := xmysql.Commit(tx); err != nil {
		t.Fatal(err)
	}
}
func drainSyncIndexes(t *testing.T, s *conversationService) {
	t.Helper()
	for _, index := range []*convsync.Index{listData(t, s).ChatIndex, listData(t, s).MessageIndex} {
		for {
			n, err := index.Project(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if n < 500 {
				break
			}
		}
	}
}

// Test-owned repositories are used only to prepare fixtures and drive the owning index.
var listFixtures sync.Map

func listData(t *testing.T, s *conversationService) listIntegrationData {
	t.Helper()
	data, exists := listFixtures.Load(s)
	if !exists {
		t.Fatal("list fixture not registered")
	}
	return data.(listIntegrationData)
}

type listIntegrationData struct {
	Readers repo.MessageReadStateRepository
	testutil.MessageQueryDependencies
	MessageIndex *convsync.Index
	ChatIndex    *convsync.Index
}

type materializedSyncPage struct {
	*pb.SyncData
	Items      []*pb.ConversationItem
	RemovedIDs []string
}

func syncAndMaterialize(t *testing.T, s *conversationService, req *pb.SyncReq) *materializedSyncPage {
	t.Helper()
	response, err := s.Sync(t.Context(), req)
	if err != nil || response.Code != 0 {
		t.Fatalf("sync: %v %v", response, err)
	}
	page := &materializedSyncPage{SyncData: response.Data, RemovedIDs: response.Data.RemovedIds}
	if len(page.ChangedIds) == 0 {
		return page
	}
	ids := make([]uint64, 0, len(page.ChangedIds))
	for _, raw := range page.ChangedIds {
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	details, err := s.Details(t.Context(), &pb.DetailsReq{Uid: req.Uid, ConvIds: ids})
	if err != nil || details.Code != 0 {
		t.Fatalf("list sync IDs: %v %v", details, err)
	}
	page.Items = details.Data.Items
	page.RemovedIDs = append(page.RemovedIDs, details.Data.RemovedIds...)
	return page
}

func TestPrivatePreviewNamesByViewer(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	if err := chat.Exec(`INSERT INTO conversation(conv_id,creator_uid,conv_type,private_uid_low,private_uid_high,member_count,member_ver) VALUES
 (1,10,1,10,10,1,1),(2,10,1,10,20,2,1);
 INSERT INTO conversation_member(conv_id,member_uid,member_ver) VALUES(1,10,1),(2,10,1),(2,20,1);
 INSERT INTO user_conversation(uid,conv_id,conv_type,state_ver) VALUES(10,1,1,1),(10,2,1,1),(20,2,1,1);`).Error; err != nil {
		t.Fatal(err)
	}
	if err := message.Exec(`INSERT INTO message(conv_id,conv_type,msg_seq,srv_msg_id,sender_uid,receiver_uid,msg_type,body,sender_name,sender_avatar,srv_ts,change_seq,unread_mode) VALUES
 (1,1,1,1,10,10,1,'saved','本人昵称','avatar.png',100,1,1),
 (2,1,1,2,10,20,1,'direct','接收人备注','avatar.png',200,1,1);
 INSERT INTO message_commit_head(conv_id,msg_seq,event_seq,preview_msg_seq,preview_visible_from_seq,preview_srv_ts)
 VALUES(1,1,1,1,1,100),(2,1,1,1,1,200);`).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		for _, tc := range []struct {
			uid    int64
			convID uint64
			want   string
		}{{10, 1, "本人昵称"}, {20, 2, "接收人备注"}, {10, 2, ""}} {
			result, err := s.Details(t.Context(), &pb.DetailsReq{Uid: tc.uid, ConvIds: []uint64{tc.convID}})
			if err != nil || len(result.GetData().GetItems()) != 1 {
				t.Fatalf("list %+v: %v %v", tc, result, err)
			}
			last := result.Data.Items[0].Last
			if last.GetSenderName() != tc.want || last.GetSenderAvatar() != "avatar.png" {
				t.Fatalf("preview %+v: %v", tc, last)
			}
		}
	}
}

func TestListRebuiltPersonalRowsInvalidateDetails(t *testing.T) {
	s, chat, db := listIntegrationService(t)
	seedListOptimization(t, chat, db)
	exec := func(sql string) {
		t.Helper()
		if err := chat.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE user_conversation SET state_ver=1,created_ts=100,remark='old' WHERE uid=42")
	list := func() []*pb.ConversationItem {
		t.Helper()
		resp, err := s.Details(t.Context(), &pb.DetailsReq{Uid: 42, ConvIds: []uint64{1, 2, 3}})
		if err != nil || len(resp.GetData().GetItems()) != 3 {
			t.Fatalf("list: %v %v", resp, err)
		}
		return resp.Data.Items
	}
	for _, item := range list() {
		if item.GetLast().GetMsgSeq() != 1 || item.UnreadCount != 1 || item.Settings.Remark != "old" {
			t.Fatalf("initial item: %v", item)
		}
	}
	// 保持版本号和消息水位不变。前两行分别只改变清空或入群边界，第三行重建后更新备注。
	exec(`UPDATE conversation_member SET clear_seq=1 WHERE conv_id=1 AND member_uid=42;
UPDATE conversation_member SET min_visible_seq=2 WHERE conv_id=2 AND member_uid=42;
DELETE FROM user_conversation WHERE uid=42;
INSERT INTO user_conversation(uid,conv_id,conv_type,state_ver,created_ts,clear_seq,min_visible_seq,remark)
VALUES (42,1,2,1,100,1,0,'old'),(42,2,2,1,100,0,2,'old'),(42,3,2,1,101,0,0,'new')`)
	items := list()
	for _, item := range items[:2] {
		if item.Last != nil || item.UnreadCount != 0 {
			t.Fatalf("stale preview or count: %v", item)
		}
	}
	if items[2].Settings.Remark != "new" || items[2].GetLast().GetMsgSeq() != 1 {
		t.Fatalf("stale settings: %v", items[2])
	}
}

func TestListMembershipAuditBothDirections(t *testing.T) {
	_, chat, db := listIntegrationService(t)
	seedListOptimization(t, chat, db)
	if err := chat.Exec(`UPDATE conversation SET conv_type=1 WHERE conv_id=1;
UPDATE user_conversation SET conv_type=1,removed_ts=100 WHERE conv_id=1;
UPDATE user_conversation SET member_status=2 WHERE conv_id=2;
DELETE FROM user_conversation WHERE conv_id=3`).Error; err != nil {
		t.Fatal(err)
	}
	audit, err := os.ReadFile("../../../../scripts/mysql/examples/check_list_membership.sql")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct{ Uid, ConvId uint64 }
	if err := chat.Raw(string(audit)).Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	found := map[uint64]bool{}
	for _, row := range rows {
		if row.Uid != 42 {
			t.Fatalf("wrong user: %v", row)
		}
		found[row.ConvId] = true
	}
	if len(rows) != 2 || !found[2] || !found[3] {
		t.Fatalf("unexpected mismatches: %v", rows)
	}
}
