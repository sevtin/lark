package service

import (
	"context"
	"slices"
	"testing"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/msgwire"
	pb "lark/pkg/proto/pb_msg"
)

type recallMessages struct {
	repo.MessageRepository
	original *pb.Message
	created  *po.Message
}

func (r *recallMessages) GetTx(context.Context, *gorm.DB, uint64, uint64) (*pb.Message, error) {
	return r.original, nil
}
func (r *recallMessages) UpdateTx(context.Context, *gorm.DB, uint64, uint64, map[string]any) error {
	return nil
}
func (r *recallMessages) CreateTx(_ context.Context, _ *gorm.DB, row *po.Message) error {
	r.created = row
	return nil
}

type recallRules struct {
	repo.MessageUserRuleRepository
	tx     *gorm.DB
	copied []po.MessageUserRule
}

func (r *recallRules) List(context.Context, uint64, uint64) ([]*po.MessageUserRule, error) {
	panic("recall must use its transaction")
}
func (r *recallRules) ListTx(_ context.Context, tx *gorm.DB, _ uint64, _ uint64) ([]*po.MessageUserRule, error) {
	if tx != r.tx {
		panic("recall changed transaction")
	}
	return []*po.MessageUserRule{{Uid: 10}, {Uid: 20}}, nil
}
func (r *recallRules) CreateManyTx(_ context.Context, tx *gorm.DB, rows []po.MessageUserRule) error {
	if tx != r.tx {
		panic("recall changed transaction")
	}
	r.copied = append(r.copied, rows...)
	return nil
}

type recallHeads struct {
	repo.MessageCommitHeadRepository
}

func (recallHeads) AdvanceTx(context.Context, *gorm.DB, *po.MessageCommitHead, uint64) error {
	return nil
}

type recallSummary struct {
	repo.MessageReadStateRepository
}

func (recallSummary) ReplaceRecalledPreviewTx(context.Context, *gorm.DB, uint64, []uint64, uint64, uint64, uint64) error {
	return nil
}

func TestRecallPreservesRoutingAndCopiesAudienceInTransaction(t *testing.T) {
	if err := xsnowflake.NewSnowflake(1); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name          string
		convType      uint32
		receiver      uint64
		originalScope uint32
		wantScope     uint32
		wantTargets   []int64
	}{
		{name: "public direct", convType: 1, receiver: 20},
		{name: "legacy restricted direct", convType: 1, receiver: 20, originalScope: 1},
		{name: "restricted group", convType: 2, originalScope: 1, wantScope: 1, wantTargets: []int64{10, 20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var floors []int64
			allocator := recallAllocator(func(_ context.Context, key string, floor int64) (int64, error) {
				if key != "42" {
					t.Fatalf("sequence key = %q", key)
				}
				floors = append(floors, floor)
				return floor + 1, nil
			})
			// Repository doubles assert the same transaction is used for audience reads/writes.
			tx := new(gorm.DB)
			messages := &recallMessages{original: &pb.Message{
				ConvId: 42, ConvType: tc.convType, SenderUid: 10, ReceiverUid: tc.receiver, MsgSeq: 3, VisibilityScope: tc.originalScope,
			}}
			rules := &recallRules{tx: tx}
			s := &Store{nowMillis: func() int64 { return 1234 }, Messages: messages, Rules: rules, Heads: recallHeads{}, Reads: recallSummary{}, Sequences: &Sequences{Messages: allocator, Events: allocator}}
			head := &po.MessageCommitHead{ConvId: 42, MsgSeq: 10, EventSeq: 5, TotalMsgCount: 8}
			notice, err := s.recall(t.Context(), tx, head, &pb.RecallReq{Uid: 10, ConvId: 42, MsgSeq: 3})
			if err != nil {
				t.Fatal(err)
			}
			if want := []int64{5, 6, 10}; !slices.Equal(floors, want) {
				t.Fatalf("sequence floors = %v, want %v", floors, want)
			}
			if head.TotalMsgCount != 8 {
				t.Fatalf("recall changed cumulative count or wrong boundary: %+v", head)
			}
			m := messages.created
			if m == nil || m.SenderUid != 10 || m.ReceiverUid != tc.receiver || m.ConvType != tc.convType || m.MsgSeq != 11 || m.UnreadMode != 0 {
				t.Fatalf("recall routing or unread semantics lost: %+v", m)
			}
			if m.VisibilityScope != tc.wantScope || notice.VisibilityScope != tc.wantScope || len(rules.copied) != len(tc.wantTargets) {
				t.Fatalf("recall lost scope or audience: %v, %v", notice, rules.copied)
			}
			for i, row := range rules.copied {
				if row.ConvId != m.ConvId || row.MsgSeq != m.MsgSeq || row.Uid != uint64(tc.wantTargets[i]) || row.IsUnreadTarget != 0 {
					t.Fatalf("incorrect copied audience rule: %+v", row)
				}
			}
			// Reproduce outbox encoding with the stored tip and resolved audience.
			notice.ConvId, notice.Operation = 42, pb.MsgOperation_MSG_OPERATION_RECALL
			message := &pb.Message{ConvId: m.ConvId, ConvType: m.ConvType, SenderUid: m.SenderUid, ReceiverUid: m.ReceiverUid}
			envelope, err := msgwire.Notification(notice, message)
			if err != nil || envelope.GetMsg().GetSenderUid() != 10 || envelope.GetMsg().GetReceiverUid() != tc.receiver ||
				!slices.Equal(envelope.GetTargetUids(), tc.wantTargets) {
				t.Fatalf("invalid relay routing: %v %v", envelope, err)
			}
		})
	}
}

type recallAllocator func(ctx context.Context, key string, after int64) (int64, error)

func (a recallAllocator) NextAfter(ctx context.Context, key string, after int64) (int64, error) {
	return a(ctx, key, after)
}
