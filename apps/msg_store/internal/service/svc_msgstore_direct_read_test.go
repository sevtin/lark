package service

import (
	"context"
	"errors"
	"gorm.io/gorm"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xsnowflake"
	"testing"

	"google.golang.org/protobuf/proto"
	event "lark/pkg/proto/pb_event"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

type directReadNotifier struct {
	beforeSend func()
	calls      int
	fail       bool
	targets    []uint64
	body       *event.DirectReadEvent
}

func (n *directReadNotifier) Send(_ context.Context, targets []uint64, actor uint64, kind event.EventType, body proto.Message) error {
	if n.beforeSend != nil {
		n.beforeSend()
	}
	n.calls++
	n.targets = targets
	n.body = body.(*event.DirectReadEvent)
	if actor != 10 || kind != event.EventType_EVENT_TYPE_DIRECT_READ {
		return errors.New("invalid actor or event type")
	}
	if n.fail {
		return errors.New("event publish failed")
	}
	return nil
}
func TestDirectReadNotificationScopeAndIgnoredPublishFailure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		kind   uint32
		target uint64
		fail   bool
		calls  int
	}{
		{"private", 1, 20, false, 1}, {"publish failure", 1, 20, true, 1}, {"saved", 1, 10, false, 0}, {"group", 2, 0, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			notifier := &directReadNotifier{fail: tc.fail}
			store := &Store{events: notifier}
			command := &mq.MsgCommand{ConvType: tc.kind, ReceiverUid: tc.target, Operation: &mq.MsgCommand_MarkRead{MarkRead: &pb.MarkReadReq{Uid: 10, ConvId: 9, ReadSeq: 7}}}
			store.notifyDirectRead(t.Context(), command, 7)
			if notifier.calls != tc.calls {
				t.Fatalf("calls=%d", notifier.calls)
			}
			if tc.calls > 0 && (len(notifier.targets) != 1 || notifier.targets[0] != 20 || notifier.body.ConvId != 9 || notifier.body.Uid != 10 || notifier.body.ReadSeq != 7) {
				t.Fatalf("invalid receipt: %v", notifier.body)
			}
		})
	}
}

type directReadHeads struct {
	repo.MessageCommitHeadRepository
}

func (directReadHeads) LockTx(context.Context, *gorm.DB, uint64) (*po.MessageCommitHead, error) {
	return &po.MessageCommitHead{ConvId: 9, MsgSeq: 12}, nil
}

type directReadReceipts struct {
	repo.MessageRequestReceiptRepository
}

func (directReadReceipts) GetTx(context.Context, *gorm.DB, uint64, string, string) (*po.MessageRequestReceipt, error) {
	return nil, gorm.ErrRecordNotFound
}
func (directReadReceipts) CreateTx(context.Context, *gorm.DB, *po.MessageRequestReceipt) error {
	return nil
}

type directReadOutbox struct{ repo.MessageOutboxRepository }

func (directReadOutbox) CreateTx(context.Context, *gorm.DB, *po.MessageOutbox) error { return nil }
func TestDirectReadOnlyAfterSuccessfulCommit(t *testing.T) {
	if err := xsnowflake.NewSnowflake(1); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name           string
		seq            uint64
		commitFailure  bool
		publishFailure bool
		calls          int
	}{
		{"advance", 12, false, false, 1}, {"publish failure", 12, false, true, 1}, {"commit failure", 12, true, false, 0}, {"unchanged", 8, false, false, 0}, {"old request", 3, false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := outboxTestDB(t)
			mock.ExpectBegin()
			commit := mock.ExpectCommit()
			if tc.commitFailure {
				commit.WillReturnError(errors.New("commit failed"))
			}
			notifier := &directReadNotifier{fail: tc.publishFailure, beforeSend: func() {
				if err := mock.ExpectationsWereMet(); err != nil {
					t.Fatalf("event before commit: %v", err)
				}
			}}
			store := NewStore(Dependencies{State: storeTestEpoch{}, DB: db, Events: notifier, Heads: directReadHeads{}, Reads: &markReadState{}, Counts: &partialCount{}, SyncPending: &markReadPending{}, Receipts: directReadReceipts{}, Outbox: directReadOutbox{}})
			err := store.Apply(t.Context(), &mq.MsgCommand{ConvType: 1, ReceiverUid: 20, Operation: &mq.MsgCommand_MarkRead{MarkRead: &pb.MarkReadReq{Uid: 10, ConvId: 9, ConvType: 1, ReadSeq: tc.seq, RequestUuid: "550e8400-e29b-41d4-a716-446655440000"}}})
			if (err != nil) != tc.commitFailure || notifier.calls != tc.calls {
				t.Fatalf("error=%v events=%d", err, notifier.calls)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type storeTestEpoch struct{ repo.ServiceStateRepository }

func (storeTestEpoch) Epoch(context.Context) (string, error) { return "", nil }

func (storeTestEpoch) EpochTx(context.Context, *gorm.DB) (string, error) { return "", nil }
