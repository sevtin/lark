package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"

	groupclient "lark/apps/group/client"
	"lark/apps/internal/convaccess"
	"lark/domain/cache"
	dto "lark/pkg/proto/dto_msg"
	group "lark/pkg/proto/pb_group"
	pb "lark/pkg/proto/pb_history"
	msg "lark/pkg/proto/pb_msg"
)

type loadingMessageCache struct {
	cache.MessageCache
	get func(context.Context, uint64) (*msg.Message, error)
}

func (c loadingMessageCache) Get(ctx context.Context, _ uint64, seq uint64) (*msg.Message, error) {
	return c.get(ctx, seq)
}

func (c loadingMessageCache) GetBatch(ctx context.Context, _ string, convID uint64, metadata []*dto.ListMessage) (map[uint64]*msg.Message, error) {
	rows := map[uint64]*msg.Message{}
	for _, row := range metadata {
		body, err := c.Get(ctx, convID, row.MsgSeq)
		if err != nil {
			return nil, err
		}
		rows[row.MsgSeq] = body
	}
	return rows, nil
}

func TestPinnedLoaderReadsConcurrentlyInCandidateOrder(t *testing.T) {
	service := fixture()
	service.routing = convaccess.New(friendStub{access: &dto.Access{ConvId: 2, ConvType: 1, MemberUid: 7}}, nil)
	service.dependencies.HistoryWindow = historyWindowStub{messages: messageStub{seqs: []uint64{10, 9, 8, 7, 6, 5, 3, 2, 1}}}
	var active, peak, calls atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	service.dependencies.MessageCache = loadingMessageCache{get: func(ctx context.Context, seq uint64) (*msg.Message, error) {
		calls.Add(1)
		current := active.Add(1)
		defer active.Add(-1)
		for observed := peak.Load(); current > observed; observed = peak.Load() {
			if peak.CompareAndSwap(observed, current) {
				break
			}
		}
		if current == 2 {
			select {
			case started <- struct{}{}:
			default:
			}
		}
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &msg.Message{ConvId: 2, MsgSeq: seq}, nil
	}}
	result := make(chan []*msg.Message, 1)
	failed := make(chan error, 1)
	go func() {
		response, err := service.visibleMessages(t.Context(), &dto.Access{ConvType: 1}, 7, 2, []uint64{10, 9, 8, 7, 6, 5, 3, 2, 1})
		if err != nil {
			failed <- err
			return
		}
		result <- response
	}()
	// Two independent reads must overlap; release all readers before inspecting ordering.
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("history messages still load serially")
	}
	once.Do(func() { close(release) })
	select {
	case err := <-failed:
		t.Fatal(err)
	case response := <-result:
		for index, seq := range []uint64{10, 9, 8, 7, 6, 5, 3, 2, 1} {
			if response[index].MsgSeq != seq {
				t.Fatalf("candidate order changed: %v", response)
			}
		}
		if peak.Load() < 2 || peak.Load() > 8 || calls.Load() != 9 {
			t.Fatalf("active peak=%d calls=%d", peak.Load(), calls.Load())
		}
	case <-time.After(time.Second):
		t.Fatal("history request did not complete")
	}
}

func TestMessageLoadFailureCancelsOtherReaders(t *testing.T) {
	service := fixture()
	ready := make(chan struct{})
	canceled := make(chan struct{})
	failure := errors.New("message storage unavailable")
	service.dependencies.MessageCache = loadingMessageCache{get: func(ctx context.Context, seq uint64) (*msg.Message, error) {
		if seq == 5 {
			<-ready
			return nil, failure
		}
		close(ready)
		<-ctx.Done()
		close(canceled)
		return nil, ctx.Err()
	}}
	_, err := service.visibleMessages(t.Context(), &dto.Access{}, 7, 2, []uint64{5, 3})
	if !errors.Is(err, failure) {
		t.Fatalf("storage failure hidden: %v", err)
	}
	select {
	case <-canceled:
	default:
		t.Fatal("other reader was not canceled")
	}
}

func TestListStopsLoadingOncePageIsFull(t *testing.T) {
	service := fixture()
	service.dependencies.HistoryWindow = historyWindowStub{messages: messageStub{seqs: []uint64{5, 3, 2}}}
	var calls atomic.Int32
	service.dependencies.MessageCache = loadingMessageCache{get: func(_ context.Context, seq uint64) (*msg.Message, error) {
		calls.Add(1)
		return &msg.Message{ConvId: 2, MsgSeq: seq}, nil
	}}
	response, err := service.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1, Limit: 2})
	if err != nil || calls.Load() != 2 || response.GetData().GetNextSeq() != 3 || !response.GetData().GetHasMore() {
		t.Fatalf("speculative reads or wrong cursor: calls=%d response=%v err=%v", calls.Load(), response, err)
	}
}

func TestListKeepsFilteredScanBounded(t *testing.T) {
	service := fixture()
	service.routing = convaccess.New(friendStub{access: &dto.Access{ConvId: 2, ConvType: 1, MemberUid: 7}}, nil)
	seqs := make([]uint64, 201)
	rows := map[uint64]*msg.Message{}
	for index := range seqs {
		seqs[index] = uint64(201 - index)
		rows[seqs[index]] = &msg.Message{ConvId: 2, MsgSeq: seqs[index], Status: msg.MsgStatus_MSG_STATUS_REVOKED}
	}
	service.dependencies.HistoryWindow = historyWindowStub{messages: messageStub{seqs: seqs, rows: rows}}
	var calls atomic.Int32
	service.dependencies.MessageCache = loadingMessageCache{get: func(_ context.Context, seq uint64) (*msg.Message, error) {
		calls.Add(1)
		return &msg.Message{ConvId: 2, MsgSeq: seq, Status: msg.MsgStatus_MSG_STATUS_REVOKED}, nil
	}}
	response, err := service.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1, Limit: 100})
	if err != nil || calls.Load() != 0 || len(response.GetData().GetItems()) != 0 || response.GetData().GetNextSeq() != 2 || !response.GetData().GetHasMore() {
		t.Fatalf("filtered scan changed: calls=%d response=%v err=%v", calls.Load(), response, err)
	}
}

type changedBodyCache struct{ cacheStub }

func (c changedBodyCache) GetBatch(ctx context.Context, epoch string, id uint64, rows []*dto.ListMessage) (map[uint64]*msg.Message, error) {
	bodies, err := c.cacheStub.GetBatch(ctx, epoch, id, rows)
	delete(bodies, 3)
	return bodies, err
}

func TestListRechecksChangedBodyBeforeAdvancing(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		s := fixture()
		s.dependencies.HistoryWindow = historyWindowStub{messages: messageStub{seqs: []uint64{3, 2}}}
		current := &msg.Message{ConvId: 2, MsgSeq: 3, ChangeSeq: 1, Body: []byte("edited")}
		want := uint64(3)
		if revoked {
			current.Status = msg.MsgStatus_MSG_STATUS_REVOKED
			want = 2
		}
		s.dependencies.MessageCache = changedBodyCache{cacheStub{messages: map[uint64]*msg.Message{3: current, 2: {ConvId: 2, MsgSeq: 2}}}}
		r, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1, Limit: 1})
		if err != nil || len(r.GetData().GetItems()) != 1 || r.Data.Items[0].MsgSeq != want || r.Data.NextSeq != want || r.Data.HasMore == revoked {
			t.Fatalf("revoked=%v page=%v err=%v", revoked, r, err)
		}
	}
}

type historyGroupAccess struct{ groupclient.GroupClient }

func (historyGroupAccess) Access(_ context.Context, req *group.AccessReq, _ ...grpc.CallOption) (*group.AccessResp, error) {
	return &group.AccessResp{Data: &dto.Access{ConvId: req.ConvId, ConvType: req.ConvType, MemberUid: uint64(req.Uid)}}, nil
}

func TestListSharedWindowFiltersEachAudience(t *testing.T) {
	s := fixture()
	s.routing = convaccess.New(nil, historyGroupAccess{})
	bodies := map[uint64]*msg.Message{
		6: {ConvId: 2, MsgSeq: 6, VisibilityScope: 1, MsgType: msg.MsgType_MSG_TYPE_OPERATION_TIP, RefSeq: 3},
		5: {ConvId: 2, MsgSeq: 5, VisibilityScope: 1},
		2: {ConvId: 2, MsgSeq: 2},
	}
	s.dependencies.HistoryWindow = historyWindowStub{messages: messageStub{seqs: []uint64{6, 5, 2}, rows: bodies}}
	s.dependencies.MessageCache = cacheStub{messages: bodies}
	for _, kind := range []uint32{2, 3} {
		for _, uid := range []int64{7, 99, 8} {
			r, err := s.List(t.Context(), &pb.ListReq{Uid: uid, ConvId: 2, ConvType: kind, Limit: 2})
			if err != nil {
				t.Fatal(err)
			}
			items := r.GetData().GetItems()
			if uid == 99 {
				if len(items) != 1 || items[0].MsgSeq != 2 || r.Data.HasMore || r.Data.NextSeq != 2 {
					t.Fatalf("non-target saw restricted content or missed public message: %v", r)
				}
			} else if len(items) != 2 || items[0].MsgSeq != 6 || items[1].MsgSeq != 5 || !r.Data.HasMore || r.Data.NextSeq != 5 {
				t.Fatalf("target lost restricted message or notice: %v", r)
			}
		}
	}
}
