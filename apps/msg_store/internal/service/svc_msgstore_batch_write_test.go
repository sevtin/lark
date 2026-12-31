package service

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/bytedance/sonic"
	"gorm.io/gorm"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/msgforward"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
	"seqb"
)

type batchWriteFixture struct {
	t          *testing.T
	tx         *gorm.DB
	messages   []*po.Message
	heads      []*po.MessageCommitHead
	bases      []po.MessageReadState
	receipts   map[string]*po.MessageRequestReceipt
	outbox     []*po.MessageOutbox
	changes    []*po.MessageChange
	syncIDs    []uint64
	failOutbox error
	writes     int
}

func (f *batchWriteFixture) transaction(tx *gorm.DB) {
	f.t.Helper()
	if tx == nil {
		f.t.Fatal("nil transaction")
	}
	if f.tx == nil {
		f.tx = tx
	}
	if f.tx != tx {
		f.t.Fatal("repositories did not share transaction")
	}
}

type batchHeads struct {
	repo.MessageCommitHeadRepository
	f *batchWriteFixture
}

func (r batchHeads) LockManyTx(_ context.Context, tx *gorm.DB, ids []uint64) ([]*po.MessageCommitHead, error) {
	r.f.transaction(tx)
	heads := make([]*po.MessageCommitHead, 0, len(ids))
	for _, id := range ids {
		heads = append(heads, &po.MessageCommitHead{ConvId: id, MsgSeq: 10, EventSeq: 20, TotalMsgCount: 4})
	}
	return heads, nil
}
func (r batchHeads) AdvanceManyTx(_ context.Context, tx *gorm.DB, heads []*po.MessageCommitHead) error {
	r.f.transaction(tx)
	r.f.heads = heads
	return nil
}

type batchMessages struct {
	repo.MessageRepository
	f *batchWriteFixture
}

func (r batchMessages) CreateManyTx(_ context.Context, tx *gorm.DB, rows []*po.Message) error {
	r.f.transaction(tx)
	r.f.messages = rows
	r.f.writes++
	return nil
}

type batchReads struct {
	repo.MessageReadStateRepository
	f *batchWriteFixture
}

func (r batchReads) IncrementSenderCountsTx(_ context.Context, tx *gorm.DB, rows []po.MessageReadState) error {
	r.f.transaction(tx)
	r.f.bases = rows
	return nil
}

type batchReceipts struct {
	repo.MessageRequestReceiptRepository
	f *batchWriteFixture
}

func (r batchReceipts) FindForwardTx(_ context.Context, tx *gorm.DB, _ uint64, _ []string) (map[string]*po.MessageRequestReceipt, error) {
	r.f.transaction(tx)
	return r.f.receipts, nil
}
func (r batchReceipts) CreateManyTx(_ context.Context, tx *gorm.DB, rows []*po.MessageRequestReceipt) error {
	r.f.transaction(tx)
	for _, row := range rows {
		r.f.receipts[row.RequestUuid] = row
	}
	return nil
}

type batchOutbox struct {
	repo.MessageOutboxRepository
	f *batchWriteFixture
}

func (r batchOutbox) CreateManyTx(_ context.Context, tx *gorm.DB, rows []*po.MessageOutbox) error {
	r.f.transaction(tx)
	r.f.outbox = rows
	return r.f.failOutbox
}

type batchChanges struct {
	repo.MessageChangeRepository
	f *batchWriteFixture
}

func (r batchChanges) CreateManyTx(_ context.Context, tx *gorm.DB, rows []*po.MessageChange) error {
	r.f.transaction(tx)
	r.f.changes = rows
	return nil
}

type batchSync struct {
	repo.ConversationSyncPendingRepository
	f *batchWriteFixture
}

func (r batchSync) EnqueueConversationsTx(_ context.Context, tx *gorm.DB, ids []uint64) error {
	r.f.transaction(tx)
	r.f.syncIDs = ids
	return nil
}

type batchEpoch struct {
	repo.ServiceStateRepository
	f *batchWriteFixture
}

func (r batchEpoch) EpochTx(_ context.Context, tx *gorm.DB) (string, error) {
	r.f.transaction(tx)
	return "epoch", nil
}

type batchNumbers struct {
	calls    int
	fail     error
	failures map[string]error
}

func (r *batchNumbers) NextAfter(context.Context, string, int64) (int64, error) {
	panic("batch writer used per-conversation sequence allocation")
}
func (r *batchNumbers) NextBatchAfter(_ context.Context, floors map[string]int64) (*seqb.BatchResult, error) {
	r.calls++
	if r.fail != nil {
		return nil, r.fail
	}
	values := make(map[string]int64, len(floors))
	for id, floor := range floors {
		if r.failures[id] == nil {
			values[id] = floor + 1
		}
	}
	return &seqb.BatchResult{Values: values, Failures: r.failures}, nil
}
func newBatchWriteTest(t *testing.T) (*Store, *batchWriteFixture, *batchNumbers) {
	f := &batchWriteFixture{t: t, receipts: map[string]*po.MessageRequestReceipt{}}
	sequences := new(batchNumbers)
	store := NewStore(Dependencies{Messages: batchMessages{f: f}, Heads: batchHeads{f: f}, Reads: batchReads{f: f}, Receipts: batchReceipts{f: f}, Outbox: batchOutbox{f: f}, Changes: batchChanges{f: f}, SyncPending: batchSync{f: f}, State: batchEpoch{f: f}, Sequences: &Sequences{Messages: sequences, Events: sequences}})
	store.nowMillis = func() int64 { return 123456 }
	var id uint64 = 1000
	store.newID = func() uint64 { id++; return id }
	return store, f, sequences
}
func writeTestBatch(count int) *mq.MQBatchForwardBatch {
	batch := &mq.MQBatchForwardBatch{Forward: &mq.BatchForwardContent{Uid: 42, ExpectedServerEpoch: "epoch", Mode: pb.ForwardMode_FORWARD_MODE_MERGED, Messages: []*pb.Message{{ConvId: 3, ConvType: 2, MsgSeq: 1, SrvMsgId: 5, MsgType: pb.MsgType_MSG_TYPE_TEXT, SenderUid: 77, SenderName: "原始发送人", SenderAvatar: "original-avatar", SrvTs: 999, Body: []byte(`{"content":"source"}`)}}, Title: "转发"}, RequestUuid: "550e8400-e29b-41d4-a716-446655440000", EventId: 99, TargetCount: uint32(count)}
	for i := 1; i <= count; i++ {
		batch.Targets = append(batch.Targets, &mq.BatchForwardTarget{ConvId: uint64(i), ConvType: 2, MemberVer: 9, SenderName: "发送者", SenderAvatar: "avatar"})
	}
	return batch
}
func TestForwardWriteUsesOneTransactionAndBatchAllocators(t *testing.T) {
	store, f, numbers := newBatchWriteTest(t)
	db, mock := outboxTestDB(t)
	store.DB = db
	mock.ExpectBegin()
	mock.ExpectCommit()
	batch := writeTestBatch(msgforward.BatchSize)
	if err := store.writeForwardBatch(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	if numbers.calls != 2 || f.writes != 1 || len(f.messages) != 500 || len(f.bases) != 500 || len(f.outbox) != 500 || len(f.syncIDs) != 500 || len(f.changes) != 500 {
		t.Fatalf("batch sizes messages=%d outbox=%d sync=%d allocations=%d writes=%d", len(f.messages), len(f.outbox), len(f.syncIDs), numbers.calls, f.writes)
	}
	merged := new(pb.MergeMsg)
	if err := sonic.UnmarshalString(f.messages[0].Body, merged); err != nil {
		t.Fatal(err)
	}
	if len(merged.Items) != 1 || merged.Items[0].SenderUid != 77 || merged.Items[0].SenderName != "原始发送人" || merged.Items[0].SenderAvatar != "original-avatar" || merged.Items[0].SrvTs != 999 {
		t.Fatalf("merged body lost ordinary message identity snapshot: %v", merged)
	}

	for i, message := range f.messages {
		if message.MsgSeq != 11 || message.ChangeSeq != 21 || message.SenderUid != 42 || message.ReceiverUid != 0 || message.SenderName != "发送者" || message.UnreadMode != 1 {
			t.Fatalf("message=%v", message)
		}
		if f.bases[i].MsgCount != 1 || f.bases[i].Uid != 42 || f.heads[i].TotalMsgCount != 5 || f.heads[i].PreviewMsgSeq != 11 {
			t.Fatal("counter or preview differs from ordinary forward")
		}
		var notice mq.MsgNotification
		if err := sonic.UnmarshalString(*f.outbox[i].Payload, &notice); err != nil {
			t.Fatal(err)
		}
		if len(notice.ExcludedUids) != 1 || notice.ExcludedUids[0] != 42 || notice.MemberVer != 9 {
			t.Fatal("sender exclusion or member snapshot lost")
		}
	}
	// Replay is a read-only idempotent commit, without another allocation or write.
	f.tx = nil
	mock.ExpectBegin()
	mock.ExpectCommit()
	if err := store.writeForwardBatch(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	if numbers.calls != 2 || f.writes != 1 {
		t.Fatal("replay allocated or wrote messages again")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func TestForwardWriteFailureRollsBackWholeBatch(t *testing.T) {
	for _, phase := range []string{"sequence", "outbox"} {
		t.Run(phase, func(t *testing.T) {
			store, f, numbers := newBatchWriteTest(t)
			db, mock := outboxTestDB(t)
			store.DB = db
			failure := errors.New("injected " + phase + " error")
			if phase == "sequence" {
				numbers.fail = failure
			} else {
				f.failOutbox = failure
			}
			mock.ExpectBegin()
			mock.ExpectRollback()
			if err := store.writeForwardBatch(t.Context(), writeTestBatch(2)); !errors.Is(err, failure) {
				t.Fatalf("got %v", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestForwardBatchRejectsWrongPartitionAndDuplicateTargets(t *testing.T) {
	batch := writeTestBatch(1)
	key := "42:" + batch.RequestUuid
	if err := validateForwardBatch(batch, key); err != nil {
		t.Fatal(err)
	}
	if err := validateForwardBatch(batch, "wrong"); err == nil {
		t.Fatal("wrong partition accepted")
	}
	batch.Targets = append(batch.Targets, batch.Targets[0])
	if err := validateForwardBatch(batch, key); err == nil {
		t.Fatal("duplicate target accepted")
	}
	if value := msgforward.ChildUUID(batch.RequestUuid, 1); value == strconv.FormatUint(1, 10) {
		t.Fatal("missing stable request identity")
	}
}

func TestForwardWriteFiltersIndividualMessageAndEventAllocationFailures(t *testing.T) {
	store, f, _ := newBatchWriteTest(t)
	db, mock := outboxTestDB(t)
	store.DB = db
	store.Sequences.Events = &batchNumbers{failures: map[string]error{"1": errors.New("event sequence exhausted")}}
	store.Sequences.Messages = &batchNumbers{failures: map[string]error{"2": errors.New("message sequence exhausted")}}
	mock.ExpectBegin()
	mock.ExpectCommit()
	if err := store.writeForwardBatch(t.Context(), writeTestBatch(3)); err != nil {
		t.Fatal(err)
	}
	if len(f.messages) != 1 || f.messages[0].ConvId != 3 || len(f.heads) != 1 || len(f.bases) != 1 || len(f.receipts) != 1 || len(f.outbox) != 1 || len(f.changes) != 1 || len(f.syncIDs) != 1 || f.syncIDs[0] != 3 {
		t.Fatal("failed sequence targets entered business writes")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestForwardWriteReceiptConflictDoesNotBlockOtherConversations(t *testing.T) {
	store, f, _ := newBatchWriteTest(t)
	db, mock := outboxTestDB(t)
	store.DB = db
	batch := writeTestBatch(3)
	uuid := msgforward.ChildUUID(batch.RequestUuid, 2)
	f.receipts[uuid] = &po.MessageRequestReceipt{ConvId: 2, RequestUuid: uuid, RequestHash: "different-payload"}
	mock.ExpectBegin()
	mock.ExpectCommit()
	if err := store.writeForwardBatch(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	if len(f.messages) != 2 || f.messages[0].ConvId != 1 || f.messages[1].ConvId != 3 {
		t.Fatal("single receipt conflict interrupted other targets")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestIndividualForwardWritesOriginalTypeAndUsesStablePerSourceUUID(t *testing.T) {
	store, f, numbers := newBatchWriteTest(t)
	db, mock := outboxTestDB(t)
	store.DB = db
	batch := writeTestBatch(2)
	batch.Forward.Mode = pb.ForwardMode_FORWARD_MODE_INDIVIDUAL
	batch.Forward.Messages[0].MsgType = pb.MsgType_MSG_TYPE_TEXT
	batch.Forward.Messages[0].Body = []byte(`{"content":"original"}`)
	mock.ExpectBegin()
	mock.ExpectCommit()
	if err := store.writeForwardBatch(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	firstID := *f.messages[0].CliMsgId
	if f.messages[0].MsgType != uint32(pb.MsgType_MSG_TYPE_TEXT) || f.messages[0].Body != string(batch.Forward.Messages[0].Body) || f.messages[0].ReplySeq != 0 || f.messages[0].VisibilityScope != 0 || f.messages[0].ForwardParentId != 5 {
		t.Fatalf("individual forward copied context or changed body: %v", f.messages[0])
	}
	f.tx = nil
	mock.ExpectBegin()
	mock.ExpectCommit()
	if err := store.writeForwardBatch(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	if f.writes != 1 || numbers.calls != 2 {
		t.Fatal("replay duplicated individual messages")
	}
	batch.SourceIndex = 1
	batch.Forward.Messages[0].SrvMsgId = 6
	batch.Forward.Messages[0].MsgSeq = 2
	f.tx = nil
	mock.ExpectBegin()
	mock.ExpectCommit()
	if err := store.writeForwardBatch(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	if *f.messages[0].CliMsgId == firstID || f.writes != 2 {
		t.Fatal("different sources shared a child UUID")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
