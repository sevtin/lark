package service

import (
	"context"
	"testing"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/domain/query"
	"lark/domain/repo"
	history "lark/pkg/proto/pb_history"
	pb "lark/pkg/proto/pb_msg"
)

type partialCount struct {
	query.MessageCountQuery
	calls int
}

func (q *partialCount) BaseTx(context.Context, *gorm.DB, uint64, *history.MessageCountBoundary) (int64, error) {
	q.calls++
	return -2, nil
}

type markReadState struct {
	repo.MessageReadStateRepository
	written  uint64
	snapshot int64
}

func (r *markReadState) ReadSeqTx(context.Context, *gorm.DB, uint64, uint64) (uint64, error) {
	return 8, nil
}

func (r *markReadState) StoreReadTx(_ context.Context, _ *gorm.DB, _ uint64, _ uint64, seq uint64, snapshot int64) error {
	r.written, r.snapshot = seq, snapshot
	return nil
}

type markReadPending struct {
	repo.ConversationSyncPendingRepository
	uid    uint64
	convID uint64
}

func (p *markReadPending) EnqueueTx(_ context.Context, _ *gorm.DB, uid uint64, convID uint64) error {
	p.uid, p.convID = uid, convID
	return nil
}

func TestMarkReadNotifiesEffectiveWatermarkAndOnlyEnqueuesAdvance(t *testing.T) {
	for _, tc := range []struct {
		name      string
		requested uint64
		written   uint64
		snapshot  int64
		queries   int
	}{
		{name: "late request", requested: 3},
		{name: "duplicate watermark", requested: 8},
		{name: "partial", requested: 10, written: 10, snapshot: -2, queries: 1},
		{name: "tail", requested: 12, written: 12, snapshot: 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pending := &markReadPending{}
			reads := &markReadState{}
			counts := &partialCount{}
			store := &Store{Counts: counts, Reads: reads, SyncPending: pending}
			req := &pb.MarkReadReq{ConvId: 42, Uid: 10, ReadSeq: tc.requested}
			head := &po.MessageCommitHead{ConvId: 42, MsgSeq: 12, EventSeq: 27, TotalMsgCount: 9}
			notice, advanced, err := store.markRead(t.Context(), new(gorm.DB), head, req)
			if err != nil || notice.GetUid() != req.Uid || notice.GetMsgSeq() != max(tc.requested, 8) {
				t.Fatalf("notice=%v err=%v", notice, err)
			}
			if advanced != (tc.written > 0) {
				t.Fatalf("advanced=%v written=%d", advanced, tc.written)
			}
			if counts.calls != tc.queries || reads.written != tc.written || reads.snapshot != tc.snapshot {
				t.Fatalf("queries=%d written=%d base=%d", counts.calls, reads.written, reads.snapshot)
			}
			if tc.written > 0 && (pending.uid != uint64(req.Uid) || pending.convID != req.ConvId) {
				t.Fatal("advance did not enqueue the caller's conversation")
			}
			if tc.written == 0 && (pending.uid != 0 || pending.convID != 0) {
				t.Fatal("unchanged read state enqueued a sync event")
			}
		})
	}
}
