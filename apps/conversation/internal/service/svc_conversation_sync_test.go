package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	historyclient "lark/apps/history/client"
	"lark/domain/cache"
	"lark/domain/repo"
	dto "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_conversation"
	historypb "lark/pkg/proto/pb_history"
)

type syncClockStub struct {
	repo.ConversationSyncClockRepository
}

func (syncClockStub) Read(context.Context) (*dto.ConversationSyncPosition, error) {
	return &dto.ConversationSyncPosition{StateId: "chat", Revision: 5}, nil
}

type syncHistoryStub struct {
	historyclient.MessageQueryClient
}

func (syncHistoryStub) MessageSyncPosition(context.Context, *historypb.MessageSyncPositionReq, ...grpc.CallOption) (*historypb.MessageSyncPositionResp, error) {
	return &historypb.MessageSyncPositionResp{Data: &dto.ConversationSyncPosition{StateId: "message", Revision: 3}}, nil
}

type syncPagerStub struct {
	t   *testing.T
	err error
}

func (f syncPagerStub) Page(_ context.Context, uid, after, through, revision, convID, owner uint64, limit int) ([]*dto.ConversationSyncChange, error) {
	f.t.Helper()
	if uid != 42 || after != 2 || through != 5 || revision != 3 || convID != 8 || owner != 0 || limit != 2 {
		f.t.Fatalf("incorrect chat sync range or keyset")
	}
	if f.err != nil {
		return nil, f.err
	}
	return []*dto.ConversationSyncChange{{Revision: 4, ConvId: 9}, {Revision: 5, ConvId: 10, Uid: 42}}, nil
}

type syncUsersStub struct {
	repo.UserConversationRepository
}

func (syncUsersStub) FindActiveIDs(_ context.Context, _ uint64, _ []uint64) ([]uint64, error) {
	return []uint64{9}, nil
}

type syncCursorStub struct {
	t         *testing.T
	published bool
}

func (f *syncCursorStub) Read(_ context.Context, uid int64, kind, token string) (*cache.ConversationSyncCursor, error) {
	f.t.Helper()
	if uid != 42 || kind != "page" || token != "cursor" {
		f.t.Fatalf("incorrect cursor lookup")
	}
	return &cache.ConversationSyncCursor{
		Token: "baseline", Revision: 3, ConvID: 8,
		Positions: map[string]cache.ConversationIndexPosition{
			"chat": {StateID: "chat", Revision: 5}, "message": {StateID: "message", Revision: 3},
		},
		Previous: map[string]cache.ConversationIndexPosition{
			"chat": {StateID: "chat", Revision: 2}, "message": {StateID: "message", Revision: 3},
		},
	}, nil
}

func (f *syncCursorStub) Publish(_ context.Context, uid int64, state *cache.ConversationSyncCursor, hasMore bool) (string, string, error) {
	f.t.Helper()
	f.published = true
	if uid != 42 || !hasMore || state.Revision != 5 || state.ConvID != 10 || state.Owner != 42 || state.Token != "baseline" ||
		state.Positions["chat"] != (cache.ConversationIndexPosition{StateID: "chat", Revision: 5}) {
		f.t.Fatalf("incorrect sync checkpoint: %+v", state)
	}
	return "baseline", "next", nil
}

func TestSyncResumesChatPageWithoutExternalServices(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "publishes checkpoint"},
		{name: "query failure leaves checkpoint unchanged", err: errors.New("chat query failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cursor := &syncCursorStub{t: t}
			s := &conversationService{query: QueryDependencies{
				State: syncEpoch{}, Clock: syncClockStub{}, History: syncHistoryStub{}, Users: syncUsersStub{},
				ChatChanges: syncPagerStub{t: t, err: tc.err}, SyncCursors: cursor,
			}}
			resp, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 42, Cursor: "cursor", Limit: 2})
			if tc.err != nil {
				if status.Code(err) != codes.Internal || cursor.published || resp != nil {
					t.Fatalf("expected query failure without publication, got response %v and error %v", resp, err)
				}
				return
			}
			data := resp.GetData()
			if err != nil || !cursor.published || data.GetNextCursor() != "next" || !data.GetHasMore() ||
				!slices.Equal(data.GetChangedIds(), []string{"9"}) || !slices.Equal(data.GetRemovedIds(), []string{"10"}) {
				t.Fatalf("Sync() = %v, %v", resp, err)
			}
		})
	}
}

type sparseSyncHistory struct {
	historyclient.MessageQueryClient
	requests []*historypb.MessageSyncChangesReq
}

func (h *sparseSyncHistory) MessageSyncChanges(_ context.Context, req *historypb.MessageSyncChangesReq, _ ...grpc.CallOption) (*historypb.MessageSyncChangesResp, error) {
	h.requests = append(h.requests, req)
	var rows []*dto.ConversationSyncChange
	for id := req.ConvId + 1; id <= 11 && len(rows) < int(req.Limit); id++ {
		rows = append(rows, &dto.ConversationSyncChange{ConvId: id, Revision: 1})
	}
	return &historypb.MessageSyncChangesResp{Data: rows}, nil
}

type sparseSyncUsers struct {
	repo.UserConversationRepository
}

func (sparseSyncUsers) FindActiveIDs(_ context.Context, _ uint64, ids []uint64) ([]uint64, error) {
	var active []uint64
	for _, id := range ids {
		if id >= 8 {
			active = append(active, id)
		}
	}
	return active, nil
}

func TestSparseMessageSyncWidensScanWithoutSkippingPrefetchedCandidates(t *testing.T) {
	history := new(sparseSyncHistory)
	service := &conversationService{query: QueryDependencies{History: history, Users: sparseSyncUsers{}}}
	state := &cache.ConversationSyncCursor{
		Source:    1,
		Positions: map[string]cache.ConversationIndexPosition{"message": {Revision: 1}},
	}
	first := new(pb.SyncData)
	if err := service.syncChangesPage(t.Context(), 42, state, first, 2); err != nil {
		t.Fatal(err)
	}
	if !first.HasMore || !slices.Equal(first.ChangedIds, []string{"8", "9"}) || state.ConvID != 9 {
		t.Fatalf("unexpected first page or cursor: %v %+v", first, state)
	}
	if len(history.requests) != 3 || history.requests[0].Limit != 2 || history.requests[1].Limit != 4 || history.requests[2].Limit != 8 {
		t.Fatalf("unexpected scan sizes: %v", history.requests)
	}
	next := new(pb.SyncData)
	if err := service.syncChangesPage(t.Context(), 42, state, next, 3); err != nil {
		t.Fatal(err)
	}
	if next.HasMore || !slices.Equal(next.ChangedIds, []string{"10", "11"}) || history.requests[3].ConvId != 9 {
		t.Fatalf("prefetched candidates lost: %v, requests %v", next, history.requests)
	}
}

type syncEpoch struct{ repo.ServiceStateRepository }

func (syncEpoch) Epoch(context.Context) (string, error) { return "test", nil }
func (syncHistoryStub) MessageSources(context.Context, *historypb.MessageSourcesReq, ...grpc.CallOption) (*historypb.MessageSourcesResp, error) {
	return &historypb.MessageSourcesResp{Data: &historypb.MessageSourcesData{Epoch: "test"}}, nil
}
