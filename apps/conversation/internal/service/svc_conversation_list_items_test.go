package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"google.golang.org/grpc"
	"gorm.io/gorm"

	"lark/domain/cache"
	"lark/domain/repo"
	group "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_conversation"
	history "lark/pkg/proto/pb_history"
)

type measuredMessageQuery struct {
	history.MessageQueryServiceClient
	sources  func(context.Context, *history.MessageSourcesReq)
	metadata func()
}

func (q measuredMessageQuery) MessageSources(ctx context.Context, req *history.MessageSourcesReq, options ...grpc.CallOption) (*history.MessageSourcesResp, error) {
	if q.sources != nil {
		q.sources(ctx, req)
	}
	return q.MessageQueryServiceClient.MessageSources(ctx, req, options...)
}
func (q measuredMessageQuery) MessageMetadata(ctx context.Context, req *history.MessageMetadataReq, options ...grpc.CallOption) (*history.MessageMetadataResp, error) {
	response, err := q.MessageQueryServiceClient.MessageMetadata(ctx, req, options...)
	if q.metadata != nil {
		q.metadata()
	}
	return response, err
}

func (q measuredMessageQuery) MessageMetadataBatch(ctx context.Context, req *history.MessageMetadataBatchReq, options ...grpc.CallOption) (*history.MessageMetadataBatchResp, error) {
	response, err := q.MessageQueryServiceClient.MessageMetadataBatch(ctx, req, options...)
	if q.metadata != nil {
		q.metadata()
	}
	return response, err
}

func seedListOptimization(t *testing.T, chat *gorm.DB, message *gorm.DB) {
	t.Helper()
	for _, query := range []struct {
		db  *gorm.DB
		sql string
	}{
		{chat, `INSERT INTO conversation(conv_id,creator_uid,conv_type,conv_name) VALUES(1,42,2,'one'),(2,42,2,'two'),(3,42,2,'three');
INSERT INTO conversation_member(conv_id,member_uid) VALUES(1,42),(2,42),(3,42);
INSERT INTO user_conversation(uid,conv_id,conv_type) VALUES(42,1,2),(42,2,2),(42,3,2);`},
		{message, `INSERT INTO message(conv_id,msg_seq,srv_msg_id,sender_uid,msg_type,body,unread_mode,srv_ts,change_seq) VALUES(1,1,1,7,1,'a',1,100,1),(2,1,2,7,1,'b',1,100,1),(3,1,3,7,1,'c',1,100,1);
INSERT INTO message_commit_head(conv_id,msg_seq,event_seq,total_msg_count,preview_msg_seq,preview_visible_from_seq,preview_srv_ts)
 VALUES(1,1,1,1,1,1,100),(2,1,1,1,1,1,100),(3,1,1,1,1,1,100);`},
	} {
		if err := query.db.Exec(query.sql).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestListDetailHotPathUsesOnlyPageVersions(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	seedListOptimization(t, chat, message)
	ids := []uint64{3, 1, 2}
	var fullChat, deletionCounts atomic.Int64
	if err := chat.Callback().Query().After("gorm:query").Register("test:compact", func(db *gorm.DB) {
		sql := db.Statement.SQL.String()
		if strings.Contains(sql, "conv_name") || strings.Contains(sql, "remark") {
			fullChat.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := message.Callback().Query().After("gorm:query").Register("test:deletion-count", func(db *gorm.DB) {
		if strings.Contains(strings.ToLower(db.Statement.SQL.String()), "count(") {
			deletionCounts.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var calls []bool
	s.query.History = measuredMessageQuery{MessageQueryServiceClient: s.query.History, sources: func(_ context.Context, req *history.MessageSourcesReq) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, req.VersionsOnly)
		if len(req.ConvIds) != 3 {
			t.Errorf("source validation was not batched: %v", req.ConvIds)
		}
	}}
	items, err := s.retryListItems(t.Context(), 42, ids)
	if err != nil || len(items) != 3 || items[0].Conversation.ConvId != 3 || items[1].UnreadCount != 1 {
		t.Fatalf("cold list: %v %v", items, err)
	}
	// Compact before/after, full hydration, and one post-recovery validation.
	mu.Lock()
	count := len(calls)
	mu.Unlock()
	if count != 4 {
		t.Fatalf("cold source RPCs=%d, want 4 independent of miss count", count)
	}
	beforeChat, beforeCounts := fullChat.Load(), deletionCounts.Load()
	items, err = s.retryListItems(t.Context(), 42, ids)
	if err != nil || len(items) != 3 {
		t.Fatalf("hot list: %v %v", items, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 5 || !calls[4] || fullChat.Load() != beforeChat || deletionCounts.Load() != beforeCounts {
		t.Fatalf("hot path fetched complete sources: calls=%v chat=%d counts=%d", calls, fullChat.Load()-beforeChat, deletionCounts.Load()-beforeCounts)
	}
}

func TestListDetailCacheInvalidatesOnStoredCountChange(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	seedListOptimization(t, chat, message)
	list := func() uint64 {
		t.Helper()
		response, err := s.Details(t.Context(), &pb.DetailsReq{Uid: 42, ConvIds: []uint64{1}})
		if err != nil || len(response.GetData().GetItems()) != 1 {
			t.Fatalf("list detail: %v %v", response, err)
		}
		return response.Data.Items[0].UnreadCount
	}
	if got := list(); got != 1 {
		t.Fatalf("initial unread=%d", got)
	}
	if err := message.Exec("INSERT INTO message_read_state(conv_id,uid,msg_count) VALUES(1,42,1)").Error; err != nil {
		t.Fatal(err)
	}
	if got := list(); got != 0 {
		t.Fatalf("cached unread survived stored baseline change: %d", got)
	}
}

func TestBatchProjectionChangeDoesNotPublishPartialResults(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	seedListOptimization(t, chat, message)
	views, err := s.listSources(t.Context(), 42, []uint64{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	s.query.History = measuredMessageQuery{MessageQueryServiceClient: s.query.History, metadata: func() {
		once.Do(func() {
			if err := message.Exec("UPDATE message_commit_head SET event_seq=2 WHERE conv_id=2").Error; err != nil {
				t.Error(err)
			}
		})
	}}
	if err := s.resolveProjections(t.Context(), 42, views); !errors.Is(err, errListChanged) {
		t.Fatalf("changed batch accepted: %v", err)
	}
	keys := make([]cache.ConversationProjectionKey, 0, len(views))
	for _, v := range views {
		keys = append(keys, cache.ConversationProjectionKey{ConvID: v.info.ConvId, Version: v.projectionVersion})
	}
	cached, err := s.query.Projections.ReadBatch(t.Context(), 42, keys)
	if err != nil || len(cached) != 0 {
		t.Fatalf("failed batch published projections: %v %v", cached, err)
	}
	if _, err := s.retryListItems(t.Context(), 42, []uint64{1, 2, 3}); err != nil {
		t.Fatalf("fresh retry failed: %v", err)
	}
}

type changingListSettings struct {
	repo.UserConversationRepository
	change func()
}

func (r changingListSettings) FindListSettings(ctx context.Context, uid uint64, ids []uint64) ([]*group.ConversationListSettings, error) {
	rows, err := r.UserConversationRepository.FindListSettings(ctx, uid, ids)
	if err == nil {
		r.change()
	}
	return rows, err
}

func TestListDetailsRetryChatChangesDuringHydration(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	seedListOptimization(t, chat, message)
	var once sync.Once
	s.query.Users = changingListSettings{UserConversationRepository: s.query.Users, change: func() {
		once.Do(func() {
			if err := chat.Exec("UPDATE user_conversation SET remark='changed',state_ver=state_ver+1 WHERE uid=42 AND conv_id=1").Error; err != nil {
				t.Error(err)
			}
		})
	}}
	items, err := s.retryListItems(t.Context(), 42, []uint64{1})
	if err != nil || len(items) != 1 || items[0].Settings.Remark != "changed" {
		t.Fatalf("unbracketed chat data: %v %v", items, err)
	}
}

func TestListDetailsPreserveRepeatedRequestPositions(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	seedListOptimization(t, chat, message)
	for range 2 {
		items, err := s.retryListItems(t.Context(), 42, []uint64{1, 99, 1, 2})
		if err != nil || len(items) != 4 || items[0] == nil || items[2] == nil || items[1] != nil || items[0].Conversation.ConvId != 1 || items[2].Conversation.ConvId != 1 || items[3].Conversation.ConvId != 2 {
			t.Fatalf("request positions lost: %v %v", items, err)
		}
	}
}
