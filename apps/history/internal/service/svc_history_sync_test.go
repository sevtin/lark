package service

import (
	"context"
	"errors"
	"math"
	"testing"

	"gorm.io/gorm"

	"lark/apps/internal/convaccess"
	"lark/domain/cache"
	"lark/domain/po"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	pb "lark/pkg/proto/pb_history"
	msg "lark/pkg/proto/pb_msg"
)

type changePageStub struct {
	repo.MessageChangeRepository
	after, seq, through uint64
	rows                []*po.MessageChange
	err                 error
}

func (c *changePageStub) Page(_ context.Context, _ uint64, _ uint64, after uint64, seq uint64, through uint64, _ int) ([]*po.MessageChange, error) {
	c.after, c.seq, c.through = after, seq, through
	return c.rows, c.err
}

type calibrationMessages struct {
	repo.MessageRepository
	revoked *msg.Message
}

func (r calibrationMessages) Get(_ context.Context, convID uint64, seq uint64) (*msg.Message, error) {
	if r.revoked != nil && r.revoked.ConvId == convID && r.revoked.MsgSeq == seq {
		return r.revoked, nil
	}
	return nil, gorm.ErrRecordNotFound
}
func TestMessageSyncUsesConsumedPositionAndDoesNotReplayBaselineEvent(t *testing.T) {
	s := fixture()
	s.dependencies.Messages = calibrationMessages{}
	s.dependencies.MessageCache = missingAwareCache{s.dependencies.MessageCache}
	initial, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1})
	if err != nil {
		t.Fatal(err)
	}
	changes := &changePageStub{rows: []*po.MessageChange{{ConvId: 2, EventSeq: 1, MsgSeq: 3}, {ConvId: 2, EventSeq: 1, MsgSeq: 4}}}
	s.dependencies.Changes = changes
	page, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 7, ConvId: 2, ConvType: 1, SyncToken: initial.Data.SyncToken, Limit: 1})
	if err != nil || !page.GetData().GetHasMore() || changes.seq != math.MaxUint64 || len(page.Data.Items) != 1 {
		t.Fatalf("sync=%v err=%v after=%d,%d", page, err, changes.after, changes.seq)
	}
	changes.rows = nil
	last, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 7, ConvId: 2, ConvType: 1, SyncToken: initial.Data.SyncToken, Cursor: page.Data.NextCursor})
	if err != nil || last.Data.SyncToken == "" || changes.after != 1 || changes.seq != 3 {
		t.Fatalf("resume=%v err=%v after=%d,%d", last, err, changes.after, changes.seq)
	}
	changes.err = errors.New("database unavailable")
	if response, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 7, ConvId: 2, ConvType: 1, SyncToken: last.Data.SyncToken}); err == nil || response != nil {
		t.Fatal("query failure published a successful checkpoint")
	}
}
func TestBatchGetReturnsEveryInputWithoutClosingRanges(t *testing.T) {
	s := fixture()
	s.dependencies.Messages = calibrationMessages{}
	s.dependencies.MessageCache = missingAwareCache{s.dependencies.MessageCache}
	position, _, _, _ := s.readPosition(t.Context(), 7, 2, 1, sharedPosition)
	response, err := s.BatchGet(t.Context(), &pb.BatchGetReq{Uid: 7, ConvId: 2, ConvType: 1, Seqs: []uint64{3, 99}, AccessFingerprint: position.position.AccessFingerprint})
	if err != nil || len(response.Data.Items) != 2 || response.Data.Items[0].Availability != pb.MessageAvailability_MESSAGE_AVAILABILITY_VISIBLE || response.Data.Items[1].Availability != pb.MessageAvailability_MESSAGE_AVAILABILITY_UNAVAILABLE {
		t.Fatalf("%v %v", response, err)
	}
	changed, err := s.BatchGet(t.Context(), &pb.BatchGetReq{Uid: 7, ConvId: 2, ConvType: 1, Seqs: []uint64{3}, AccessFingerprint: "old"})
	if err != nil || changed.Code != constant.MSG_RESULT_ACCESS_CHANGED {
		t.Fatalf("%v %v", changed, err)
	}
}
func TestReadFingerprintIgnoresSendingAndUnrelatedMemberChanges(t *testing.T) {
	s := fixture()
	before, _, _, _ := s.readPosition(t.Context(), 7, 2, 1, sharedPosition)
	a := before.access
	a.MemberVer++
	a.BannedRights = 123
	a.Alias = "new alias"
	a.Role = 2
	if accessFingerprint("test", 7, a) != before.position.AccessFingerprint {
		t.Fatal("sending or unrelated member change invalidated history")
	}
	a.JoinVer++
	if accessFingerprint("test", 7, a) == before.position.AccessFingerprint {
		t.Fatal("rejoin did not invalidate history")
	}
}

type missingAwareCache struct{ cache.MessageCache }

func (c missingAwareCache) Get(ctx context.Context, convID uint64, seq uint64) (*msg.Message, error) {
	row, err := c.MessageCache.Get(ctx, convID, seq)
	if row == nil && err == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return row, err
}

func TestHiddenNewPositionDoesNotInvalidatePreviouslyCachedHistory(t *testing.T) {
	s := fixture()
	s.dependencies.Messages = calibrationMessages{}
	initial, err := s.List(t.Context(), &pb.ListReq{Uid: 7, ConvId: 2, ConvType: 1})
	if err != nil {
		t.Fatal(err)
	}
	changes := &changePageStub{rows: []*po.MessageChange{{ConvId: 2, MsgSeq: 99, EventSeq: 1, Created: true}}}
	s.dependencies.Changes = changes
	response, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 7, ConvId: 2, ConvType: 1, SyncToken: initial.Data.SyncToken})
	if err != nil || response.Data.InvalidatedRange != nil || len(response.Data.Items) != 0 || response.Data.SyncToken == "" {
		t.Fatalf("hidden new position invalidated history: %v %v", response, err)
	}
	changes.rows[0].Created = false
	changed, err := s.Sync(t.Context(), &pb.SyncReq{Uid: 7, ConvId: 2, ConvType: 1, SyncToken: initial.Data.SyncToken})
	if err != nil || changed.Data.InvalidatedRange == nil {
		t.Fatalf("old hidden mutation did not invalidate cache: %v %v", changed, err)
	}
}

func TestSyncDefersNewerVisibleEditWithoutInvalidatingHistory(t *testing.T) {
	s := fixture()
	s.dependencies.Positions = &listPositionProbe{}
	req := &pb.ListReq{Uid: 7, ConvId: 2, ConvType: constant.ConversationTypePrivate}
	initial, err := s.List(t.Context(), req)
	if err != nil || initial.GetData().GetSyncToken() == "" {
		t.Fatalf("initial list: %v %v", initial, err)
	}

	// 事件 2 编辑了位置 3。同步读取正文前，事件 3 已再次编辑同一位置。
	position := query.HistoryPosition{ConvID: 2, Epoch: "test", MsgSeq: 5, EventSeq: 2}
	positions := &listPositionProbe{before: position, after: position}
	positions.after.EventSeq = 3
	s.dependencies.Positions = positions
	changes := &changePageStub{rows: []*po.MessageChange{{ConvId: 2, MsgSeq: 3, EventSeq: 2}}}
	s.dependencies.Changes = changes
	s.dependencies.MessageCache.(cacheStub).messages[3].ChangeSeq = 3
	syncReq := &pb.SyncReq{
		Uid: req.Uid, ConvId: req.ConvId, ConvType: req.ConvType,
		SyncToken: initial.Data.SyncToken,
	}
	first, err := s.Sync(t.Context(), syncReq)
	if err != nil || first.GetData().GetSyncToken() == "" || first.Data.InvalidatedRange != nil || len(first.Data.Items) != 0 || changes.through != 2 {
		t.Fatalf("deferred edit: %v %v", first, err)
	}

	changes.rows[0].EventSeq = 3
	syncReq.SyncToken = first.Data.SyncToken
	next, err := s.Sync(t.Context(), syncReq)
	if err != nil || changes.after != 2 || changes.through != 3 || len(next.GetData().GetItems()) != 1 ||
		next.Data.Items[0].GetMessage().GetChangeSeq() != 3 || next.Data.InvalidatedRange != nil {
		t.Fatalf("next sync: %v after=%d through=%d err=%v", next, changes.after, changes.through, err)
	}
}

func TestSyncDeferredPagePreservesCursorAndPersonalDeletion(t *testing.T) {
	s := fixture()
	s.dependencies.Positions = &listPositionProbe{}
	req := &pb.ListReq{Uid: 7, ConvId: 2, ConvType: constant.ConversationTypePrivate}
	initial, err := s.List(t.Context(), req)
	if err != nil || initial.GetData().GetSyncToken() == "" {
		t.Fatalf("initial list: %v %v", initial, err)
	}

	// 位置 3 的新正文属于下一轮。当前轮的第二页仍须处理本人删除的位置 4。
	s.dependencies.Positions = &listPositionProbe{
		before: query.HistoryPosition{ConvID: 2, Epoch: "test", MsgSeq: 5, EventSeq: 3},
		after:  query.HistoryPosition{ConvID: 2, Epoch: "test", MsgSeq: 5, EventSeq: 4},
	}
	s.dependencies.Messages = calibrationMessages{}
	s.dependencies.MessageCache.(cacheStub).messages[3].ChangeSeq = 4
	changes := &changePageStub{rows: []*po.MessageChange{
		{ConvId: 2, MsgSeq: 3, EventSeq: 2},
		{ConvId: 2, MsgSeq: 4, EventSeq: 3, OwnerUid: uint64(req.Uid)},
	}}
	s.dependencies.Changes = changes
	syncReq := &pb.SyncReq{
		Uid: req.Uid, ConvId: req.ConvId, ConvType: req.ConvType,
		SyncToken: initial.Data.SyncToken, Limit: 1,
	}
	first, err := s.Sync(t.Context(), syncReq)
	if err != nil || !first.GetData().GetHasMore() || first.Data.NextCursor == "" ||
		first.Data.InvalidatedRange != nil || len(first.Data.Items) != 0 || first.Data.SyncToken != "" {
		t.Fatalf("deferred page: %v %v", first, err)
	}

	changes.rows = changes.rows[1:]
	syncReq.Cursor = first.Data.NextCursor
	last, err := s.Sync(t.Context(), syncReq)
	if err != nil || last.GetData().GetSyncToken() == "" || changes.after != 2 || changes.seq != 3 || changes.through != 3 {
		t.Fatalf("resume: %v after=%d/%d through=%d err=%v", last, changes.after, changes.seq, changes.through, err)
	}
	invalid := last.Data.InvalidatedRange
	if invalid.GetLowerSeq() != 2 || invalid.GetUpperSeq() != 5 || len(last.Data.Items) != 0 {
		t.Fatalf("personal deletion: %v", last)
	}
}

func TestSyncEditFollowedByConcurrentRecall(t *testing.T) {
	for _, tc := range []struct {
		name   string
		uid    int64
		seq    uint64
		hidden bool
	}{
		{"visible", 7, 3, false},
		{"personal deletion", 7, 4, true},
		{"outside audience", 99, 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture()
			s.routing = convaccess.New(nil, historyGroupAccess{})
			s.dependencies.Positions = &listPositionProbe{}
			req := &pb.ListReq{Uid: tc.uid, ConvId: 2, ConvType: constant.ConversationTypeGroup}
			initial, err := s.List(t.Context(), req)
			if err != nil || initial.GetData().GetSyncToken() == "" {
				t.Fatal("missing initial history baseline", err)
			}

			// 事件 2 编辑原消息，回查时撤回和提示已在同一事务提交。
			s.dependencies.Positions = &listPositionProbe{
				before: query.HistoryPosition{ConvID: 2, Epoch: "test", MsgSeq: 5, EventSeq: 2},
				after:  query.HistoryPosition{ConvID: 2, Epoch: "test", MsgSeq: 6, EventSeq: 4},
			}
			changes := &changePageStub{rows: []*po.MessageChange{{ConvId: 2, MsgSeq: tc.seq, EventSeq: 2}}}
			s.dependencies.Changes = changes
			original := &msg.Message{
				ConvId: 2, ConvType: req.ConvType, MsgSeq: tc.seq, ChangeSeq: 3,
				Status: msg.MsgStatus_MSG_STATUS_REVOKED, VisibilityScope: msgpolicy.VisibilitySelectedMembers,
			}
			s.dependencies.Messages = calibrationMessages{revoked: original}
			bodies := s.dependencies.MessageCache.(cacheStub).messages
			bodies[tc.seq] = original
			bodies[6] = &msg.Message{
				ConvId: 2, ConvType: req.ConvType, MsgSeq: 6, RefSeq: tc.seq, ChangeSeq: 4,
				MsgType: msg.MsgType_MSG_TYPE_OPERATION_TIP, VisibilityScope: msgpolicy.VisibilitySelectedMembers,
			}
			syncReq := &pb.SyncReq{Uid: req.Uid, ConvId: req.ConvId, ConvType: req.ConvType, SyncToken: initial.Data.SyncToken}
			first, err := s.Sync(t.Context(), syncReq)
			if err != nil || first.GetData().GetSyncToken() == "" || len(first.Data.Items) != 0 ||
				(first.Data.InvalidatedRange != nil) != tc.hidden {
				t.Fatalf("edit page: invalidated=%v err=%v", first.GetData().GetInvalidatedRange(), err)
			}
			changes.rows = []*po.MessageChange{
				{ConvId: 2, MsgSeq: tc.seq, EventSeq: 4},
				{ConvId: 2, MsgSeq: 6, EventSeq: 4, Created: true},
			}
			syncReq.SyncToken = first.Data.SyncToken
			next, err := s.Sync(t.Context(), syncReq)
			if err != nil || changes.after != 2 || changes.through != 4 || next.GetData().GetSyncToken() == "" {
				t.Fatalf("recall page: after=%d through=%d err=%v", changes.after, changes.through, err)
			}
			items := next.Data.Items
			if tc.hidden {
				if len(items) != 0 || next.Data.InvalidatedRange == nil {
					t.Fatal("hidden recall was exposed or not invalidated")
				}
				return
			}
			if next.Data.InvalidatedRange != nil || len(items) != 2 ||
				items[0].Availability != pb.MessageAvailability_MESSAGE_AVAILABILITY_REVOKED ||
				items[0].GetMessage().GetStatus() != msg.MsgStatus_MSG_STATUS_REVOKED || len(items[0].Message.Body) != 0 ||
				items[1].GetMessage().GetRefSeq() != tc.seq {
				t.Fatalf("unexpected recall states: %v", items)
			}
		})
	}
}
