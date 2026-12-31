package service

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/apps/internal/convaccess"
	"lark/apps/internal/socialtest"
	"lark/domain/po"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_msg"
	group "lark/pkg/proto/pb_group"
	pb "lark/pkg/proto/pb_history"
	msg "lark/pkg/proto/pb_msg"
)

type peerReadState struct {
	repo.MessageReadStateRepository
	uid uint64
	err error
}

func (r *peerReadState) ReadSeq(_ context.Context, _ uint64, uid uint64) (uint64, error) {
	r.uid = uid
	return 9, r.err
}

func TestListReturnsPrivatePeerReadSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name string
		uid  int64
		low  uint64
		high uint64
		peer uint64
		err  error
	}{
		{name: "low participant", uid: 7, low: 7, high: 9, peer: 9},
		{name: "high participant", uid: 7, low: 5, high: 7, peer: 5},
		{name: "saved messages", uid: 7, low: 7, high: 7},
		{name: "read failure", uid: 7, low: 7, high: 9, peer: 9, err: errors.New("read unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture()
			reads := &peerReadState{err: tc.err}
			s.dependencies.Readers = reads
			s.routing = convaccess.New(friendStub{access: &dto.Access{ConvId: 2, ConvType: 1, MemberUid: uint64(tc.uid), PrivateUidLow: tc.low, PrivateUidHigh: tc.high}}, nil)
			resp, err := s.List(t.Context(), &pb.ListReq{Uid: tc.uid, ConvId: 2, ConvType: 1, IncludePeerRead: true})
			if tc.err != nil {
				if err == nil {
					t.Fatal("expected read failure")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if reads.uid != tc.peer || (resp.Data.PeerReadSeq != nil) != (tc.peer != 0) {
				t.Fatalf("peer=%d response=%v", reads.uid, resp)
			}
			if tc.peer != 0 && resp.Data.GetPeerReadSeq() != 9 {
				t.Fatalf("wrong watermark: %v", resp)
			}
		})
	}
}

func TestListSkipsPeerSnapshotUnlessRequested(t *testing.T) {
	s := fixture()
	reads := &peerReadState{err: errors.New("snapshot must not be read")}
	s.dependencies.Readers = reads
	s.routing = convaccess.New(friendStub{access: &dto.Access{ConvId: 2, ConvType: 1, MemberUid: 7, PrivateUidLow: 7, PrivateUidHigh: 9}}, nil)
	resp, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1, Seq: 3})
	if err != nil || resp.Data.PeerReadSeq != nil || reads.uid != 0 {
		t.Fatalf("ordinary page queried peer snapshot: %v %v uid=%d", resp, err, reads.uid)
	}
}

func TestPeerSnapshotRequiresLiveAccess(t *testing.T) {
	for _, include := range []bool{false, true} {
		s := fixture()
		reads := &peerReadState{err: errors.New("unauthorized snapshot")}
		s.dependencies.Readers = reads
		s.routing = convaccess.New(friendStub{code: 2703}, nil)
		resp, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1, IncludePeerRead: include})
		if err != nil || resp.Code != 2703 || resp.Data != nil || reads.uid != 0 {
			t.Fatalf("denied request read data: %v %v uid=%d", resp, err, reads.uid)
		}
	}
}

func TestPeerSnapshotDoesNotChangeHistoryVisibility(t *testing.T) {
	for _, include := range []bool{false, true} {
		s := fixture()
		s.dependencies.Readers = &peerReadState{}
		s.routing = convaccess.New(friendStub{access: &dto.Access{ConvId: 2, ConvType: 1, MemberUid: 7, PrivateUidLow: 7, PrivateUidHigh: 9, MemberClearSeq: 2}}, nil)
		resp, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1, IncludePeerRead: include})
		if err != nil || len(resp.GetData().GetItems()) != 1 || resp.Data.Items[0].MsgSeq != 3 || resp.Data.HasMore {
			t.Fatalf("snapshot changed clear/delete/recall filtering: %v %v", resp, err)
		}
	}
}

func TestGroupHistoryNeverReadsPrivatePeerSnapshot(t *testing.T) {
	s := fixture()
	s.routing = convaccess.New(nil, historyGroupAccess{})
	reads := &peerReadState{err: errors.New("group must not read peer snapshot")}
	s.dependencies.Readers = reads
	for _, kind := range []uint32{2, 3} {
		resp, err := s.List(t.Context(), &pb.ListReq{Uid: 99, ConvId: 2, ConvType: kind, IncludePeerRead: true})
		if err != nil || resp.Data.PeerReadSeq != nil || reads.uid != 0 {
			t.Fatalf("group queried peer state: %v %v", resp, err)
		}
		for _, item := range resp.Data.Items {
			if item.MsgSeq == 3 || item.MsgSeq == 4 {
				t.Fatalf("group returned non-target or personally deleted message: %v", resp)
			}
		}
	}
}

type listPositionProbe struct {
	before  query.HistoryPosition
	calls   int
	after   query.HistoryPosition
	failure error
}

func (p *listPositionProbe) Current(ctx context.Context, id uint64) (query.HistoryPosition, error) {
	p.calls++
	if p.calls > 1 && p.after.Epoch != "" {
		return p.after, nil
	}
	if p.before.Epoch != "" {
		return p.before, p.failure
	}
	return query.HistoryPosition{ConvID: id, Epoch: "test", MsgSeq: 5, EventSeq: 1}, p.failure
}

func (p *listPositionProbe) ForViewer(ctx context.Context, id uint64, _ uint64) (query.HistoryListPosition, error) {
	v, err := p.Current(ctx, id)
	return query.HistoryListPosition{HistoryPosition: v}, err
}

type historyMembershipProbe struct {
	historyGroupAccess
	positions *listPositionProbe
	calls     int
}

func (a *historyMembershipProbe) Access(ctx context.Context, req *group.AccessReq, opts ...grpc.CallOption) (*group.AccessResp, error) {
	a.calls++
	if a.positions.calls == 0 {
		return nil, errors.New("access checked before initial watermark")
	}
	// 首次鉴权后立即退群，下一次鉴权必须拒绝。
	if a.calls > 1 {
		return &group.AccessResp{Code: constant.MSG_RESULT_PERMISSION_DENIED}, nil
	}
	return a.historyGroupAccess.Access(ctx, req, opts...)
}

func TestHistoryRequestDoesNotAdvanceAfterRemoval(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after query.HistoryPosition
		abort bool
	}{
		{"new message", query.HistoryPosition{ConvID: 2, Epoch: "test", MsgSeq: 6, EventSeq: 2}, false},
		{"edit or deletion", query.HistoryPosition{ConvID: 2, Epoch: "test", MsgSeq: 5, EventSeq: 2}, false},
		{"new epoch", query.HistoryPosition{ConvID: 2, Epoch: "replacement", MsgSeq: 5, EventSeq: 1}, true},
		{"message regression", query.HistoryPosition{ConvID: 2, Epoch: "test", MsgSeq: 4, EventSeq: 1}, true},
		{"event regression", query.HistoryPosition{ConvID: 2, Epoch: "test", MsgSeq: 5, EventSeq: 0}, true},
	} {
		for _, method := range []string{"List", "Sync", "BatchGet"} {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				s := fixture()
				s.routing = convaccess.New(nil, historyGroupAccess{})
				s.dependencies.Positions = &listPositionProbe{}
				req := &pb.ListReq{Uid: 7, ConvId: 2, ConvType: constant.ConversationTypeGroup, Limit: 1}
				initial, err := s.List(t.Context(), req)
				if err != nil || initial.GetData().GetSyncToken() == "" {
					t.Fatalf("initial list: %v %v", initial, err)
				}
				positions := &listPositionProbe{after: tc.after}
				access := &historyMembershipProbe{positions: positions}
				s.routing = convaccess.New(nil, access)
				s.dependencies.Positions = positions
				s.dependencies.Changes = &changePageStub{}
				s.dependencies.Messages = calibrationMessages{}
				var position *pb.ReadPosition
				var token string
				switch method {
				case "List":
					var resp *pb.ListResp
					resp, err = s.List(t.Context(), req)
					data := resp.GetData()
					if !tc.abort && (len(data.GetItems()) != 1 || data.Items[0].MsgSeq != 4 || data.GetCoveredRange().GetUpperSeq() != 5) {
						t.Fatalf("unexpected list: %v %v", resp, err)
					}
					position, token = data.GetPosition(), data.GetSyncToken()
				case "Sync":
					var resp *pb.SyncResp
					resp, err = s.Sync(t.Context(), &pb.SyncReq{Uid: req.Uid, ConvId: req.ConvId, ConvType: req.ConvType, SyncToken: initial.Data.SyncToken})
					position, token = resp.GetData().GetPosition(), resp.GetData().GetSyncToken()
				case "BatchGet":
					var resp *pb.BatchGetResp
					resp, err = s.BatchGet(t.Context(), &pb.BatchGetReq{Uid: req.Uid, ConvId: req.ConvId, ConvType: req.ConvType, AccessFingerprint: initial.Data.Position.AccessFingerprint, Seqs: []uint64{6}})
					if !tc.abort && (len(resp.GetData().GetItems()) != 1 || resp.Data.Items[0].Availability != pb.MessageAvailability_MESSAGE_AVAILABILITY_UNAVAILABLE || resp.Data.Items[0].Message != nil) {
						t.Fatalf("unexpected batch: %v %v", resp, err)
					}
					position = resp.GetData().GetPosition()
				}
				if tc.abort {
					if status.Code(err) != codes.Aborted || position != nil || token != "" {
						t.Fatalf("position=%v err=%v", position, err)
					}
				} else {
					if err != nil || position.GetCurrentMsgSeq() != 5 || position.GetObservedEventSeq() != 1 {
						t.Fatalf("position=%v err=%v", position, err)
					}
					if method != "BatchGet" {
						baseline, err := s.dependencies.Tokens.Decode(token, "baseline", req.Uid, req.ConvId)
						if err != nil || baseline.After != 1 {
							t.Fatalf("baseline=%v err=%v", baseline, err)
						}
					}
				}
				if positions.calls != 2 || access.calls != 1 {
					t.Fatalf("positions=%d access=%d", positions.calls, access.calls)
				}
				denied, err := s.List(t.Context(), req)
				if err != nil || denied.GetCode() != constant.MSG_RESULT_PERMISSION_DENIED || denied.GetData() != nil || access.calls != 2 {
					t.Fatalf("next request after removal: %v %v", denied, err)
				}
			})
		}
	}
}

func TestHistoryPositionFailurePreservesAccessDecision(t *testing.T) {
	for _, tt := range []struct {
		name       string
		accessCode int32
		wantError  codes.Code
	}{
		{"denied", constant.MSG_RESULT_PERMISSION_DENIED, codes.OK},
		{"authorized", 0, codes.Internal},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := fixture()
			s.dependencies.Positions = &listPositionProbe{failure: errors.New("position unavailable")}
			access := s.dependencies.Friend.(friendStub)
			access.code = tt.accessCode
			s.routing = convaccess.New(access, nil)
			snapshot, code, _, err := s.readPosition(t.Context(), 7, 2, constant.ConversationTypePrivate, sharedPosition)
			if snapshot != nil || code != tt.accessCode || status.Code(err) != tt.wantError {
				t.Fatalf("snapshot=%v code=%d err=%v", snapshot, code, err)
			}
		})
	}
}

func TestCanceledHistoryReadSkipsAccess(t *testing.T) {
	s := fixture()
	positions := &listPositionProbe{}
	access := &historyMembershipProbe{positions: positions}
	s.dependencies.Positions = positions
	s.routing = convaccess.New(nil, access)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, _, err := s.readPosition(ctx, 7, 2, constant.ConversationTypeGroup, listPosition)
	if status.Code(err) != codes.Canceled || access.calls != 0 {
		t.Fatalf("access=%d err=%v", access.calls, err)
	}
}

func TestListSkipsDeleteLookupWithoutSkippingAudience(t *testing.T) {
	s := fixture()
	s.dependencies.Positions = &listPositionProbe{}
	s.dependencies.Deletes = batchVisibilityDeletes{find: func(context.Context, []uint64) ([]uint64, error) {
		return nil, errors.New("unexpected delete query")
	}}
	resp, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: constant.ConversationTypePrivate, Limit: 1})
	if err != nil || len(resp.GetData().GetItems()) != 1 || resp.Data.Items[0].MsgSeq != 4 {
		t.Fatalf("private list: %v %v", resp.GetData().GetItems(), err)
	}
	s.routing = convaccess.New(nil, historyGroupAccess{})
	resp, err = s.List(t.Context(), &pb.ListReq{Uid: 99, ConvId: 2, ConvType: constant.ConversationTypeGroup})
	if err != nil || len(resp.GetData().GetItems()) != 3 || resp.Data.Items[0].MsgSeq != 4 || resp.Data.Items[1].MsgSeq != 2 || resp.Data.Items[2].MsgSeq != 1 {
		t.Fatalf("group list: %v %v", resp.GetData().GetItems(), err)
	}
}

func TestListViewerDeleteMarker(t *testing.T) {
	_, db := socialtest.Databases(t)
	positions := query.NewHistoryPositionQuery(db)
	if err := db.Exec("INSERT INTO message_commit_head(conv_id,msg_seq,event_seq) VALUES(2,5,7)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO message_read_state(conv_id,uid,has_deletes) VALUES(2,7,1),(2,8,0),(2,10,1)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO message_user_delete(conv_id,uid,msg_seq) VALUES(2,7,4),(2,8,4),(2,9,4),(3,11,4)").Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		uid     uint64
		deleted bool
	}{{7, true}, {8, true}, {9, true}, {10, false}, {11, false}} {
		p, err := positions.ForViewer(t.Context(), 2, tc.uid)
		if err != nil || p.HasDeletes != tc.deleted || p.ConvID != 2 || p.MsgSeq != 5 || p.EventSeq != 7 || p.Epoch == "" {
			t.Fatalf("uid=%d position=%+v err=%v", tc.uid, p, err)
		}
		s := fixture()
		s.dependencies.Positions = positions
		s.dependencies.Deletes = repo.NewMessageUserDeleteRepository(db)
		uid := int64(tc.uid)
		s.routing = convaccess.New(friendStub{access: &dto.Access{ConvId: 2, ConvType: 1, MemberUid: tc.uid}}, nil)
		resp, err := s.List(t.Context(), &pb.ListReq{Uid: uid, ConvId: 2, ConvType: constant.ConversationTypePrivate, Limit: 1})
		want := uint64(4)
		if tc.deleted {
			want = 3
		}
		if err != nil || len(resp.GetData().GetItems()) != 1 || resp.Data.Items[0].MsgSeq != want {
			t.Fatalf("uid=%d want seq=%d resp=%v err=%v", uid, want, resp, err)
		}
	}
}

func TestBatchGetKeepsRequestedOrderWithinInitialBounds(t *testing.T) {
	s := fixture()
	positions := &listPositionProbe{}
	s.dependencies.Positions = positions
	initial, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: constant.ConversationTypePrivate})
	if err != nil || initial.GetData() == nil {
		t.Fatalf("initial: %v %v", initial, err)
	}
	seqs := []uint64{6, 3, 1, 3}
	resp, err := s.BatchGet(t.Context(), &pb.BatchGetReq{
		Uid: 7, ConvId: 2, ConvType: constant.ConversationTypePrivate,
		AccessFingerprint: initial.Data.Position.AccessFingerprint, Seqs: seqs,
	})
	if err != nil || len(resp.GetData().GetItems()) != len(seqs) {
		t.Fatalf("batch: %v %v", resp, err)
	}
	for i, item := range resp.Data.Items {
		if item.MsgSeq != seqs[i] || (item.Message != nil) != (seqs[i] == 3) {
			t.Fatalf("item[%d]=%v", i, item)
		}
	}
}

func TestConcurrentMessageIsConsumedOnNextSync(t *testing.T) {
	s := fixture()
	next := query.HistoryPosition{ConvID: 2, Epoch: "test", MsgSeq: 6, EventSeq: 2}
	s.dependencies.Positions = &listPositionProbe{after: next}
	s.dependencies.MessageCache.(cacheStub).messages[6] = &msg.Message{ConvId: 2, MsgSeq: 6, ChangeSeq: 2}
	page, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: constant.ConversationTypePrivate, Limit: 1})
	if err != nil || page.GetData().GetSyncToken() == "" {
		t.Fatalf("page=%v err=%v", page, err)
	}
	changes := &changePageStub{rows: []*po.MessageChange{{ConvId: 2, EventSeq: 2, MsgSeq: 6, Created: true}}}
	s.dependencies.Changes = changes
	delta, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 7, ConvId: 2, ConvType: 1, SyncToken: page.Data.SyncToken})
	if err != nil || changes.after != 1 || changes.through != 2 || len(delta.GetData().GetItems()) != 1 || delta.Data.Items[0].GetMessage().GetMsgSeq() != 6 {
		t.Fatalf("delta=%v after=%d through=%d err=%v", delta, changes.after, changes.through, err)
	}
}

func TestHistoryDefersConcurrentEdit(t *testing.T) {
	s := fixture()
	s.dependencies.Positions = &listPositionProbe{after: query.HistoryPosition{ConvID: 2, Epoch: "test", MsgSeq: 5, EventSeq: 2}}
	s.dependencies.HistoryWindow = historyWindowStub{messages: messageStub{seqs: []uint64{3, 2}, rows: s.dependencies.MessageCache.(cacheStub).messages}}
	s.dependencies.MessageCache.(cacheStub).messages[3].ChangeSeq = 2
	page, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: constant.ConversationTypePrivate, Limit: 1})
	if err != nil || len(page.GetData().GetItems()) != 1 || page.Data.Items[0].MsgSeq != 2 {
		t.Fatalf("page=%v err=%v", page, err)
	}
	changes := &changePageStub{rows: []*po.MessageChange{{ConvId: 2, EventSeq: 2, MsgSeq: 3}}}
	s.dependencies.Changes = changes
	delta, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 7, ConvId: 2, ConvType: 1, SyncToken: page.Data.SyncToken})
	if err != nil || len(delta.GetData().GetItems()) != 1 || delta.Data.Items[0].GetMessage().GetChangeSeq() != 2 {
		t.Fatalf("delta=%v err=%v", delta, err)
	}
}

func TestHistoryForwardStopsAtInitialHead(t *testing.T) {
	s := fixture()
	s.dependencies.Positions = &listPositionProbe{after: query.HistoryPosition{ConvID: 2, Epoch: "test", MsgSeq: 6, EventSeq: 2}}
	rows := s.dependencies.MessageCache.(cacheStub).messages
	rows[5] = &msg.Message{ConvId: 2, MsgSeq: 5, ChangeSeq: 1}
	rows[6] = &msg.Message{ConvId: 2, MsgSeq: 6, ChangeSeq: 2}
	s.dependencies.HistoryWindow = historyWindowStub{messages: messageStub{seqs: []uint64{5, 6}, rows: rows}}
	page, err := s.List(t.Context(), &pb.ListReq{
		Uid: 7, ConvId: 2, ConvType: constant.ConversationTypePrivate, Direction: "forward", Seq: 4, Limit: 1,
	})
	data := page.GetData()
	if err != nil || len(data.GetItems()) != 1 || data.Items[0].MsgSeq != 5 || data.HasMore || data.NextCursor != "" || data.GetCoveredRange().GetUpperSeq() != 5 {
		t.Fatalf("page=%v err=%v", page, err)
	}
}

func TestBatchGetDefersConcurrentEdit(t *testing.T) {
	s := fixture()
	s.dependencies.Positions = &listPositionProbe{}
	req := &pb.ListReq{Uid: 7, ConvId: 2, ConvType: constant.ConversationTypePrivate}
	first, err := s.List(t.Context(), req)
	if err != nil || first.GetData() == nil {
		t.Fatalf("initial: %v %v", first, err)
	}
	s.dependencies.Positions = &listPositionProbe{after: query.HistoryPosition{ConvID: 2, Epoch: "test", MsgSeq: 5, EventSeq: 2}}
	s.dependencies.MessageCache.(cacheStub).messages[3].ChangeSeq = 2
	batch, err := s.BatchGet(t.Context(), &pb.BatchGetReq{
		Uid: req.Uid, ConvId: req.ConvId, ConvType: req.ConvType,
		Seqs: []uint64{3}, AccessFingerprint: first.Data.Position.AccessFingerprint,
	})
	items := batch.GetData().GetItems()
	if err != nil || len(items) != 1 || items[0].Message != nil || items[0].Availability != pb.MessageAvailability_MESSAGE_AVAILABILITY_UNAVAILABLE {
		t.Fatalf("batch=%v err=%v", batch, err)
	}
}
