package service

import (
	"context"
	"errors"
	"gorm.io/gorm"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	friend_client "lark/apps/friend/client"
	"lark/apps/internal/convaccess"
	user_client "lark/apps/user/client"
	"lark/domain/cache"
	"lark/domain/po"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/constant"
	"lark/pkg/messagesync"
	df "lark/pkg/proto/dto_friend"
	dto "lark/pkg/proto/dto_msg"
	du "lark/pkg/proto/dto_user"
	friend "lark/pkg/proto/pb_friend"
	pb "lark/pkg/proto/pb_history"
	msg "lark/pkg/proto/pb_msg"
	user "lark/pkg/proto/pb_user"
)

type friendStub struct {
	friend_client.FriendClient
	access *dto.Access
	code   int32
}

func (f friendStub) Access(context.Context, *friend.AccessReq, ...grpc.CallOption) (*friend.AccessResp, error) {
	return &friend.AccessResp{Code: f.code, Data: f.access}, nil
}
func (f friendStub) ValidateMembers(context.Context, *friend.ValidateMembersReq, ...grpc.CallOption) (*friend.ValidateMembersResp, error) {
	return &friend.ValidateMembersResp{Data: []*dto.Member{{MemberUid: 8}, {MemberUid: 9, MinVisibleSeq: 10}}}, nil
}
func (f friendStub) Detail(_ context.Context, r *friend.DetailReq, _ ...grpc.CallOption) (*friend.DetailResp, error) {
	return &friend.DetailResp{Data: &df.FriendDetail{FriendUid: r.TargetUid, Remark: "备注"}}, nil
}

type userStub struct{ user_client.UserClient }

func (userStub) SenderDisplay(_ context.Context, r *user.SenderDisplayReq, _ ...grpc.CallOption) (*user.SenderDisplayResp, error) {
	return &user.SenderDisplayResp{Data: &du.UserDisplay{Uid: r.Uid, Nickname: "昵称", AvatarSmall: "avatar"}}, nil
}

type messageStub struct {
	repo.MessageRepository
	seqs []uint64
	rows map[uint64]*msg.Message
}

func (m messageStub) Sequences(_ context.Context, _ uint64, cursor uint64, forward bool, _ uint32) ([]uint64, error) {
	var result []uint64
	for _, seq := range m.seqs {
		if cursor == 0 || forward && seq > cursor || !forward && seq < cursor {
			result = append(result, seq)
		}
	}
	return result, nil
}

func (m messageStub) HistoryMetadata(ctx context.Context, convID uint64, cursor uint64, lower uint64, forward bool, limit int) ([]*dto.ListMessage, error) {
	seqs, _ := m.Sequences(ctx, convID, cursor, forward, uint32(limit))
	rows := make([]*dto.ListMessage, 0, len(seqs))
	for _, seq := range seqs {
		if seq <= lower {
			continue
		}
		if len(rows) == limit {
			break
		}
		body := m.rows[seq]
		if body == nil {
			body = &msg.Message{ConvId: convID, MsgSeq: seq}
		}
		rows = append(rows, &dto.ListMessage{ConvId: convID, MsgSeq: seq, Status: uint32(body.Status), VisibilityScope: body.VisibilityScope, MsgType: uint32(body.MsgType), RefSeq: body.RefSeq, ChangeSeq: body.ChangeSeq})
	}
	return rows, nil
}

type historyWindowStub struct{ messages repo.MessageRepository }

func (w historyWindowStub) Close() {}

func (w historyWindowStub) Page(ctx context.Context, position query.HistoryPosition, cursor uint64, lower uint64, forward bool, limit int) (*cache.HistoryCandidates, error) {
	rows, err := w.messages.HistoryMetadata(ctx, position.ConvID, cursor, lower, forward, limit+1)
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}
	return &cache.HistoryCandidates{Epoch: "test", Items: rows, More: more}, err
}

type cacheStub struct {
	cache.MessageCache
	messages map[uint64]*msg.Message
	err      error
}

func (m cacheStub) Get(_ context.Context, _ uint64, seq uint64) (*msg.Message, error) {
	if m.messages[seq] == nil && m.err == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return m.messages[seq], m.err
}

func (m cacheStub) GetBatch(ctx context.Context, _ string, convID uint64, metadata []*dto.ListMessage) (map[uint64]*msg.Message, error) {
	if m.err != nil {
		return nil, m.err
	}
	rows := map[uint64]*msg.Message{}
	for _, row := range metadata {
		body, err := m.Get(ctx, convID, row.MsgSeq)
		if err != nil {
			return nil, err
		}
		if body != nil {
			rows[row.MsgSeq] = body
		}
	}
	return rows, nil
}

type deleteStub struct {
	repo.MessageUserDeleteRepository
}

func (deleteStub) Exists(_ context.Context, _ uint64, seq uint64, _ uint64) (bool, error) {
	return seq == 4, nil
}

func (deleteStub) FindDeleted(_ context.Context, _ uint64, _ uint64, seqs []uint64) ([]uint64, error) {
	var deleted []uint64
	for _, seq := range seqs {
		if seq == 4 {
			deleted = append(deleted, seq)
		}
	}
	return deleted, nil
}

type ruleStub struct{ repo.MessageUserRuleRepository }

func (ruleStub) Exists(_ context.Context, _ uint64, _ uint64, uid uint64) (bool, error) {
	return uid == 7 || uid == 8, nil
}

func (ruleStub) FindAudience(_ context.Context, _ uint64, uid uint64, seqs []uint64) ([]*dto.ListAudience, error) {
	var rows []*dto.ListAudience
	if uid == 7 || uid == 8 {
		for _, seq := range seqs {
			rows = append(rows, &dto.ListAudience{MsgSeq: seq})
		}
	}
	return rows, nil
}

type pinStub struct{ repo.MessagePinRepository }

func (pinStub) List(context.Context, uint64, uint64, uint32) ([]*po.MessagePin, error) {
	return []*po.MessagePin{{PinId: 20, MsgSeq: 4}, {PinId: 19, MsgSeq: 3}, {PinId: 18, MsgSeq: 1}}, nil
}

type readerStub struct {
	repo.MessageReadStateRepository
}

func (readerStub) Readers(context.Context, uint64, uint64, uint64, uint32) ([]*dto.Reader, error) {
	return []*dto.Reader{{Uid: 8, ReadSeq: 3}, {Uid: 9, ReadSeq: 3}, {Uid: 10, ReadSeq: 3}}, nil
}
func fixture() *historyService {
	d := Dependencies{State: historyEpoch{}, Positions: historyHeads{}, Tokens: historyTestTokens(), Friend: friendStub{access: &dto.Access{ConvId: 2, ConvType: 1, MemberUid: 7, MinVisibleSeq: 2}}, User: userStub{}, MessageCache: cacheStub{messages: map[uint64]*msg.Message{
		5: {ConvId: 2, MsgSeq: 5, Status: msg.MsgStatus_MSG_STATUS_REVOKED},
		4: {ConvId: 2, MsgSeq: 4}, 3: {ConvId: 2, MsgSeq: 3, VisibilityScope: 1}, 2: {ConvId: 2, MsgSeq: 2}, 1: {ConvId: 2, MsgSeq: 1},
	}}, Deletes: deleteStub{}, Rules: ruleStub{}, Pins: pinStub{}, Readers: readerStub{}}
	service := NewHistoryService(d).(*historyService)
	service.dependencies.HistoryWindow = historyWindowStub{messages: messageStub{seqs: []uint64{5, 4, 3, 2, 1}, rows: d.MessageCache.(cacheStub).messages}}
	return service
}
func TestListFiltersAndAdvancesCursor(t *testing.T) {
	s := fixture()
	r, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1, Limit: 1})
	if err != nil || len(r.GetData().GetItems()) != 1 || r.Data.Items[0].MsgSeq != 3 || r.Data.NextSeq != 3 || !r.Data.HasMore {
		t.Fatalf("first page: %v %v", r, err)
	}
	r, err = s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1, Limit: 1, Seq: 3})
	if err != nil || r.Data.Items[0].MsgSeq != 2 || r.Data.NextSeq != 2 {
		t.Fatalf("next page: %v %v", r, err)
	}
	r, err = s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1, Seq: 2})
	if err != nil || len(r.Data.Items) != 0 || r.Data.NextSeq != 0 || r.Data.HasMore {
		t.Fatalf("hidden end page: %v %v", r, err)
	}
}
func TestPinAndReaderVisibility(t *testing.T) {
	s := fixture()
	pins, err := s.PinnedList(t.Context(), &pb.PinnedListReq{Uid: 7, ConvId: 2, ConvType: 1, Limit: 1})
	if err != nil || len(pins.GetData().GetItems()) != 1 || pins.Data.Items[0].Message.MsgSeq != 3 || pins.Data.NextId != 19 {
		t.Fatalf("pins: %v %v", pins, err)
	}
	readers, err := s.ReaderList(t.Context(), &pb.ReaderListReq{Uid: 7, ConvId: 2, ConvType: 1, MsgSeq: 3})
	if err != nil || len(readers.GetData().GetItems()) != 1 {
		t.Fatalf("readers: %v %v", readers, err)
	}
	r := readers.Data.Items[0]
	if r.Uid != 8 || r.Nickname != "昵称" || r.Remark != "备注" || r.AvatarSmall != "avatar" || readers.Data.NextUid != 10 {
		t.Fatalf("reader projection: %v", readers)
	}
	hidden, err := s.ReaderList(t.Context(), &pb.ReaderListReq{Uid: 7, ConvId: 2, ConvType: 1, MsgSeq: 4})
	if err != nil || hidden.Code != constant.MSG_RESULT_NOT_FOUND {
		t.Fatalf("hidden target: %v %v", hidden, err)
	}
}
func TestAccessAndStorageFailures(t *testing.T) {
	s := fixture()
	s.routing = convaccess.New(friendStub{code: constant.MSG_RESULT_PERMISSION_DENIED}, nil)
	r, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1})
	if err != nil || r.Code != constant.MSG_RESULT_PERMISSION_DENIED {
		t.Fatalf("access: %v %v", r, err)
	}
	s.routing = convaccess.New(friendStub{access: &dto.Access{ConvId: 99, ConvType: 1, MemberUid: 7}}, nil)
	if _, err = s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1}); status.Code(err) != codes.Internal {
		t.Fatalf("mismatched access accepted: %v", err)
	}
	s = fixture()
	s.dependencies.MessageCache = cacheStub{err: errors.New("database unavailable")}
	if _, err = s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1}); status.Code(err) != codes.Internal {
		t.Fatalf("storage error concealed: %v", err)
	}
}

func TestSparseHistoryPageHasProgressAndForwardOrder(t *testing.T) {
	s := fixture()
	seqs := make([]uint64, 201)
	messages := make(map[uint64]*msg.Message)
	for i := range seqs {
		seq := uint64(300 - i)
		seqs[i] = seq
		messages[seq] = &msg.Message{ConvId: 2, MsgSeq: seq, Status: msg.MsgStatus_MSG_STATUS_REVOKED}
	}
	s.dependencies.HistoryWindow = historyWindowStub{messages: messageStub{seqs: seqs, rows: messages}}
	s.dependencies.MessageCache = cacheStub{messages: messages}
	r, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1})
	if err != nil || len(r.Data.Items) != 0 || !r.Data.HasMore || r.Data.NextSeq != 101 {
		t.Fatalf("sparse page stalled: %v %v", r, err)
	}
	s = fixture()
	s.dependencies.HistoryWindow = historyWindowStub{messages: messageStub{seqs: []uint64{1, 2, 3, 4, 5}, rows: s.dependencies.MessageCache.(cacheStub).messages}}
	r, err = s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1, Seq: 1, Direction: "forward"})
	if err != nil || len(r.Data.Items) != 2 || r.Data.Items[0].MsgSeq != 2 || r.Data.Items[1].MsgSeq != 3 {
		t.Fatalf("forward order: %v %v", r, err)
	}
}

func TestPrivateVisibilityDoesNotReadGroupRules(t *testing.T) {
	s := fixture()
	// A nil rules repository would panic if private history attempted a whitelist lookup.
	s.dependencies.Rules = nil
	m := &msg.Message{ConvId: 2, MsgSeq: 3, VisibilityScope: 1}
	visible, err := s.isVisible(t.Context(), &dto.Access{ConvType: 1}, 99, m)
	if err != nil || !visible {
		t.Fatalf("private visibility: %v %v", visible, err)
	}
	s.dependencies.Rules = ruleStub{}
	visible, err = s.isVisible(t.Context(), &dto.Access{ConvType: 2}, 99, m)
	if err != nil || visible {
		t.Fatalf("group whitelist bypassed: %v %v", visible, err)
	}
}

type recallDeleteStub struct {
	repo.MessageUserDeleteRepository
	err error
}

func (d recallDeleteStub) Exists(_ context.Context, _ uint64, seq uint64, _ uint64) (bool, error) {
	if seq == 4 {
		return d.err == nil, d.err
	}
	return false, nil
}

func TestRecallNoticeRespectsOriginalVisibility(t *testing.T) {
	for _, test := range []struct {
		name   string
		access *dto.Access
		ref    uint64
		want   bool
	}{
		{name: "visible recall", access: &dto.Access{}, ref: 3, want: true},
		{name: "deleted original", access: &dto.Access{}, ref: 4},
		{name: "before join", access: &dto.Access{MinVisibleSeq: 5}, ref: 3},
		{name: "global clear", access: &dto.Access{ClearSeq: 3}, ref: 3},
		{name: "personal clear", access: &dto.Access{MemberClearSeq: 3}, ref: 3},
		{name: "future reference", access: &dto.Access{}, ref: 11},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := fixture()
			s.routing = convaccess.New(friendStub{access: &dto.Access{ConvId: 2, ConvType: 1, MemberUid: 7, MinVisibleSeq: test.access.MinVisibleSeq, ClearSeq: test.access.ClearSeq, MemberClearSeq: test.access.MemberClearSeq}}, nil)
			s.dependencies.HistoryWindow = historyWindowStub{messages: messageStub{seqs: []uint64{10}}}
			s.dependencies.MessageCache = cacheStub{messages: map[uint64]*msg.Message{
				10: {ConvId: 2, MsgSeq: 10, MsgType: msg.MsgType_MSG_TYPE_OPERATION_TIP, RefSeq: test.ref},
			}}
			messages := s.dependencies.HistoryWindow.(historyWindowStub).messages.(messageStub)
			messages.rows = s.dependencies.MessageCache.(cacheStub).messages
			s.dependencies.HistoryWindow = historyWindowStub{messages: messages}
			r, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1})
			if err != nil || (len(r.GetData().GetItems()) == 1) != test.want || r.GetData().GetNextSeq() != 10 {
				t.Fatalf("recall page: %v, %v", r, err)
			}
		})
	}
	s := fixture()
	s.dependencies.Deletes = recallDeleteStub{err: errors.New("original deletion lookup failed")}
	_, err := s.isVisible(t.Context(), &dto.Access{ConvType: 1}, 7, &msg.Message{ConvId: 2, MsgSeq: 10, MsgType: msg.MsgType_MSG_TYPE_OPERATION_TIP, RefSeq: 4})
	if err == nil {
		t.Fatal("original deletion lookup failure was concealed")
	}
}

type historyWindowPages struct {
	cache.HistoryWindowCache
	page func(uint64) (*cache.HistoryCandidates, error)
}

func (w historyWindowPages) Page(_ context.Context, _ query.HistoryPosition, cursor uint64, _ uint64, _ bool, _ int) (*cache.HistoryCandidates, error) {
	return w.page(cursor)
}

type batchVisibilityDeletes struct {
	repo.MessageUserDeleteRepository
	find func(context.Context, []uint64) ([]uint64, error)
}

func (d batchVisibilityDeletes) FindDeleted(ctx context.Context, _ uint64, _ uint64, seqs []uint64) ([]uint64, error) {
	return d.find(ctx, seqs)
}

type batchVisibilityRules struct {
	repo.MessageUserRuleRepository
	find func(context.Context, []uint64) ([]*dto.ListAudience, error)
}

func (r batchVisibilityRules) FindAudience(ctx context.Context, _ uint64, _ uint64, seqs []uint64) ([]*dto.ListAudience, error) {
	return r.find(ctx, seqs)
}

func TestListContinuesAtCachedLowerBoundary(t *testing.T) {
	s := fixture()
	calls := 0
	s.dependencies.HistoryWindow = historyWindowPages{page: func(cursor uint64) (*cache.HistoryCandidates, error) {
		calls++
		if cursor == 0 {
			return &cache.HistoryCandidates{Epoch: "e", More: true, Items: []*dto.ListMessage{{ConvId: 2, MsgSeq: 5, Status: 1}, {ConvId: 2, MsgSeq: 4}}}, nil
		}
		if cursor != 4 {
			t.Fatalf("window resumed at %d", cursor)
		}
		return &cache.HistoryCandidates{Epoch: "e", Items: []*dto.ListMessage{{ConvId: 2, MsgSeq: 3}, {ConvId: 2, MsgSeq: 2}}}, nil
	}}
	r, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1, Limit: 2})
	if err != nil || len(r.GetData().GetItems()) != 2 || r.Data.Items[0].MsgSeq != 3 || r.Data.NextSeq != 2 || r.Data.HasMore || calls != 2 {
		t.Fatalf("window boundary: %v %v calls=%d", r, err, calls)
	}
}

func TestHistoryVisibilityBatchesAndCancelsIndependentLookups(t *testing.T) {
	s := fixture()
	ready := make(chan struct{})
	canceled := make(chan struct{})
	failure := errors.New("audience unavailable")
	s.dependencies.Deletes = batchVisibilityDeletes{find: func(ctx context.Context, seqs []uint64) ([]uint64, error) {
		if len(seqs) != 3 || seqs[2] != 3 {
			t.Errorf("missing recall original: %v", seqs)
		}
		close(ready)
		<-ctx.Done()
		close(canceled)
		return nil, ctx.Err()
	}}
	s.dependencies.Rules = batchVisibilityRules{find: func(_ context.Context, seqs []uint64) ([]*dto.ListAudience, error) {
		<-ready
		if len(seqs) != 1 || seqs[0] != 10 {
			t.Errorf("wrong whitelist batch: %v", seqs)
		}
		return nil, failure
	}}
	rows := []*dto.ListMessage{{ConvId: 2, MsgSeq: 11}, {ConvId: 2, MsgSeq: 10, MsgType: uint32(msg.MsgType_MSG_TYPE_OPERATION_TIP), RefSeq: 3, VisibilityScope: 1}}
	if _, err := s.batchVisibility(t.Context(), 7, 2, 2, 0, true, rows); !errors.Is(err, failure) {
		t.Fatalf("batch failure hidden: %v", err)
	}
	select {
	case <-canceled:
	default:
		t.Fatal("independent visibility read was not canceled")
	}
}

func TestHistoryPersonalDeletionRemainsLiveWithSharedCandidates(t *testing.T) {
	s := fixture()
	var hidden bool
	s.dependencies.Deletes = batchVisibilityDeletes{find: func(_ context.Context, seqs []uint64) ([]uint64, error) {
		if hidden {
			return []uint64{3}, nil
		}
		return nil, nil
	}}
	s.dependencies.HistoryWindow = historyWindowPages{page: func(uint64) (*cache.HistoryCandidates, error) {
		return &cache.HistoryCandidates{Epoch: "e", Items: []*dto.ListMessage{{ConvId: 2, MsgSeq: 3}}}, nil
	}}
	req := &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1}
	first, err := s.List(t.Context(), req)
	if err != nil || len(first.GetData().GetItems()) != 1 {
		t.Fatalf("before delete: %v %v", first, err)
	}
	hidden = true
	second, err := s.List(t.Context(), req)
	if err != nil || len(second.GetData().GetItems()) != 0 || second.Data.NextSeq != 3 {
		t.Fatalf("stale personal visibility: %v %v", second, err)
	}
}

func TestListChecksOnlyNeededVisibilityOnDensePage(t *testing.T) {
	s := fixture()
	s.routing = convaccess.New(friendStub{access: &dto.Access{ConvId: 2, ConvType: 1, MemberUid: 7}}, nil)
	items := make([]*dto.ListMessage, 201)
	bodies := make(map[uint64]*msg.Message, 201)
	for i := range items {
		seq := uint64(201 - i)
		items[i] = &dto.ListMessage{ConvId: 2, MsgSeq: seq}
		bodies[seq] = &msg.Message{ConvId: 2, MsgSeq: seq}
	}
	s.dependencies.HistoryWindow = historyWindowPages{page: func(uint64) (*cache.HistoryCandidates, error) {
		return &cache.HistoryCandidates{Epoch: "test", Items: items}, nil
	}}
	s.dependencies.MessageCache = cacheStub{messages: bodies}
	calls := 0
	s.dependencies.Deletes = batchVisibilityDeletes{find: func(_ context.Context, seqs []uint64) ([]uint64, error) {
		calls++
		if len(seqs) != 20 || seqs[0] != 201 || seqs[19] != 182 {
			t.Errorf("read visibility beyond this page: %v", seqs)
		}
		return nil, nil
	}}
	response, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1, Limit: 20})
	if err != nil || len(response.GetData().GetItems()) != 20 || response.Data.NextSeq != 182 || !response.Data.HasMore || calls != 1 {
		t.Fatalf("dense page: %v %v calls=%d", response, err, calls)
	}
}

type historyEpoch struct{ repo.ServiceStateRepository }

func (historyEpoch) Epoch(context.Context) (string, error) { return "test", nil }

type historyHeads struct{}

func (historyHeads) Current(_ context.Context, id uint64) (query.HistoryPosition, error) {
	return query.HistoryPosition{ConvID: id, Epoch: "test", MsgSeq: 9223372036854775807, EventSeq: 1}, nil
}

func (p historyHeads) ForViewer(ctx context.Context, id uint64, _ uint64) (query.HistoryListPosition, error) {
	v, err := p.Current(ctx, id)
	return query.HistoryListPosition{HistoryPosition: v, HasDeletes: true}, err
}

func historyTestTokens() *messagesync.Tokens {
	tokens, err := messagesync.NewTokens("test")
	if err != nil {
		panic(err)
	}
	return tokens
}
