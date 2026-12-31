package service

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"lark/domain/cache"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

type preDeleteCache struct {
	cache.MessageCache
	delete func(convID uint64, seq uint64) error
}

func (c preDeleteCache) Delete(_ context.Context, convID uint64, seq uint64) error {
	return c.delete(convID, seq)
}

func TestApplyInvalidatesBeforeBegin(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command *mq.MsgCommand
	}{
		{"update", &mq.MsgCommand{Operation: &mq.MsgCommand_Update{Update: &pb.UpdateReq{ConvId: 9, MsgSeq: 7}}}},
		{"recall", &mq.MsgCommand{Operation: &mq.MsgCommand_Recall{Recall: &pb.RecallReq{ConvId: 9, MsgSeq: 7}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := outboxTestDB(t)
			unavailable := errors.New("redis unavailable")
			beginFailed := errors.New("begin failed")
			calls := 0
			bodies := preDeleteCache{delete: func(convID uint64, seq uint64) error {
				if convID != 9 || seq != 7 {
					t.Fatalf("wrong target %d/%d", convID, seq)
				}
				calls++
				if calls == 1 {
					return unavailable
				}
				// 只有预删成功后才允许开启事务。
				mock.ExpectBegin().WillReturnError(beginFailed)
				return nil
			}}
			store := NewStore(Dependencies{DB: db, MessageCache: bodies, State: storeTestEpoch{}, Receipts: preDeleteReceipts{err: gorm.ErrRecordNotFound}})
			for _, want := range []error{unavailable, beginFailed} {
				if err := store.Apply(t.Context(), tc.command); !errors.Is(err, want) {
					t.Fatalf("got %v want %v", err, want)
				}
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type preDeleteReceipts struct {
	repo.MessageRequestReceiptRepository
	receipt *po.MessageRequestReceipt
	err     error
}

func (r preDeleteReceipts) Get(context.Context, uint64, string, string) (*po.MessageRequestReceipt, error) {
	return r.receipt, r.err
}

func TestApplyPreDeleteFailureResolvesCompletedCommands(t *testing.T) {
	req := &pb.RecallReq{ConvId: 9, MsgSeq: 7, Uid: 8, RequestUuid: "recall"}
	command := &mq.MsgCommand{Operation: &mq.MsgCommand_Recall{Recall: req}}
	hash, err := msgpolicy.RequestHash(req)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(Dependencies{
		State:        storeTestEpoch{},
		MessageCache: preDeleteCache{delete: func(uint64, uint64) error { return errors.New("redis unavailable") }},
		Receipts:     preDeleteReceipts{receipt: &po.MessageRequestReceipt{ConvId: 9, RequestHash: hash}},
	})
	if err := store.Apply(t.Context(), command); err != nil {
		t.Fatal(err)
	}
	req.MsgSeq++
	if err := store.Apply(t.Context(), command); status.Code(err) != codes.AlreadyExists {
		t.Fatalf("UUID conflict: %v", err)
	}
	fault := errors.New("receipt unavailable")
	store.Receipts = preDeleteReceipts{err: fault}
	if err := store.Apply(t.Context(), command); !errors.Is(err, fault) {
		t.Fatalf("lost receipt failure: %v", err)
	}
	req.ExpectedServerEpoch = "old"
	if err := store.Apply(t.Context(), command); err != nil {
		t.Fatalf("obsolete command: %v", err)
	}
}
