package service

import (
	"bytes"
	"context"
	"errors"
	"lark/pkg/msgwire"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"lark/domain/cache"
	"lark/domain/po"
	"lark/domain/repo"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

type outboxDrainRepository struct {
	repo.MessageOutboxRepository
	t         *testing.T
	first     context.Context
	rows      []*po.MessageOutbox
	claimedAt time.Time
	claims    int
	acks      int
}

func (r *outboxDrainRepository) ClaimTx(ctx context.Context, _ *gorm.DB, _ string, _ uint64, limit int) ([]*po.MessageOutbox, error) {
	r.t.Helper()
	r.claims++
	deadline, ok := ctx.Deadline()
	if !ok || (r.rows == nil && time.Until(deadline) < outboxBatchTimeout/2) {
		r.t.Fatal("claim started without enough time to dispatch the batch")
	}
	if r.claims == 1 {
		r.first = ctx
		r.claimedAt = time.Now()
		if r.rows != nil {
			return r.rows, nil
		}
		rows := make([]*po.MessageOutbox, limit)
		for i := range rows {
			payload, err := sonic.MarshalString(&mq.MsgNotification{EventId: uint64(i + 1), Uid: 12, ConvId: 9, Operation: msgwire.OperationType("mark_read"), MsgSeq: 1})
			if err != nil {
				r.t.Fatal(err)
			}
			rows[i] = &po.MessageOutbox{EventId: uint64(i + 1), Payload: &payload}
		}
		return rows, nil
	}
	if r.first.Err() != context.Canceled {
		r.t.Fatal("previous batch still owns the deadline of the next claim")
	}
	return nil, nil
}

func (r *outboxDrainRepository) Ack(context.Context, uint64, string, uint64) error {
	r.acks++
	return nil
}

type outboxDrainPublisher struct{}

func (outboxDrainPublisher) EnQueue(proto.Message, string) (int32, int64, error) {
	return 0, 0, nil
}

func TestDrainOutboxGivesEachClaimItsOwnDeadline(t *testing.T) {
	db, mock := outboxTestDB(t)
	for range 2 {
		mock.ExpectBegin()
		mock.ExpectCommit()
	}
	outbox := &outboxDrainRepository{t: t}
	store := NewStore(Dependencies{DB: db, Outbox: outbox, Producer: outboxDrainPublisher{}})
	store.leaseRandom = bytes.NewReader(make([]byte, 2*outboxLeaseTokenBytes))
	if err := store.drainOutbox(t.Context()); err != nil {
		t.Fatal(err)
	}
	if outbox.claims != 2 || outbox.acks != outboxBatchSize {
		t.Fatalf("outbox drained %d batches and confirmed %d events", outbox.claims, outbox.acks)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func outboxTestDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	conn, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: conn, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	return db, mock
}

type outboxInvalidationCache struct {
	cache.MessageCache
	outbox  *outboxDrainRepository
	deleted int
}

func (c *outboxInvalidationCache) Delete(_ context.Context, convID uint64, seq uint64) error {
	c.outbox.t.Helper()
	if convID != 9 || seq != uint64(c.deleted+1) || time.Since(c.outbox.claimedAt) < messageCacheSecondDeleteDelay {
		c.outbox.t.Errorf("unexpected or premature invalidation: conv_id=%d seq=%d", convID, seq)
	}
	c.deleted++
	return nil
}

type outboxNotificationMessages struct{ repo.MessageRepository }

func (outboxNotificationMessages) Get(_ context.Context, convID uint64, seq uint64) (*pb.Message, error) {
	return &pb.Message{ConvId: convID, ConvType: 2, MsgSeq: seq}, nil
}

func TestOutboxBatchSharesPostCommitInvalidationWait(t *testing.T) {
	db, mock := outboxTestDB(t)
	mock.ExpectBegin()
	mock.ExpectCommit()
	outbox := &outboxDrainRepository{t: t}
	for seq := uint64(1); seq <= 6; seq++ {
		notice := &mq.MsgNotification{EventId: seq, ConvId: 9, Operation: msgwire.OperationType("update"), MsgSeq: seq}
		if seq%2 == 0 {
			notice.Operation = pb.MsgOperation_MSG_OPERATION_RECALL
			notice.RefSeq = seq
			notice.MsgSeq += 10
		}
		payload, err := sonic.MarshalString(notice)
		if err != nil {
			t.Fatal(err)
		}
		outbox.rows = append(outbox.rows, &po.MessageOutbox{EventId: seq, Payload: &payload})
	}
	messageCache := &outboxInvalidationCache{outbox: outbox}
	store := NewStore(Dependencies{
		DB: db, Outbox: outbox, Producer: outboxDrainPublisher{},
		MessageCache: messageCache, Messages: outboxNotificationMessages{},
	})
	ctx, cancel := context.WithTimeout(t.Context(), 4*messageCacheSecondDeleteDelay)
	defer cancel()
	count, err := store.dispatchBatch(ctx)
	if err != nil || count != len(outbox.rows) || outbox.acks != count || messageCache.deleted != count {
		t.Fatalf("batch delivered %d events, confirmed %d, invalidated %d: %v", count, outbox.acks, messageCache.deleted, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

type outboxAckRecorder struct {
	repo.MessageOutboxRepository
	ids    chan uint64
	failID uint64
	err    error
}

func (r *outboxAckRecorder) Ack(_ context.Context, id uint64, token string, _ uint64) error {
	if token != "lease" {
		return errors.New("unexpected lease token")
	}
	r.ids <- id
	if id == r.failID {
		return r.err
	}
	return nil
}

func outboxTestEvent(t *testing.T, eventID, convID uint64, operation string) *po.MessageOutbox {
	t.Helper()
	notice := &mq.MsgNotification{EventId: eventID, ConvId: convID, Operation: msgwire.OperationType(operation), MsgSeq: 1}
	if operation == "mark_read" {
		notice.Uid = 42
	}
	payload, err := sonic.MarshalString(notice)
	if err != nil {
		t.Fatal(err)
	}
	return &po.MessageOutbox{EventId: eventID, Payload: &payload}
}

func TestOutboxDelayOnlyBlocksSameConversation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		acks := &outboxAckRecorder{ids: make(chan uint64, 3)}
		cache := &outboxInvalidationCache{outbox: &outboxDrainRepository{t: t, claimedAt: time.Now()}}
		store := NewStore(Dependencies{Outbox: acks, Producer: outboxDrainPublisher{}, Messages: outboxNotificationMessages{}, MessageCache: cache})
		rows := []*po.MessageOutbox{
			outboxTestEvent(t, 1, 9, "update"),
			outboxTestEvent(t, 2, 9, "mark_read"),
			outboxTestEvent(t, 3, 10, "send"),
		}
		done := make(chan error, 1)
		claimedAt := time.Now()
		go func() { done <- store.dispatchPending(t.Context(), rows, "lease", claimedAt) }()
		synctest.Wait()
		if len(acks.ids) != 1 || <-acks.ids != 3 {
			t.Fatal("expected only the independent conversation to be confirmed before invalidation")
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if cache.deleted != 1 || len(acks.ids) != 2 || <-acks.ids != 1 || <-acks.ids != 2 {
			t.Fatal("update must be invalidated and confirmed before the personal receipt")
		}
	})
}

func TestOutboxLostLeaseStopsOnlyFailedConversation(t *testing.T) {
	lost := errors.New("lost lease")
	acks := &outboxAckRecorder{ids: make(chan uint64, 4), failID: 1, err: lost}
	store := NewStore(Dependencies{Outbox: acks, Producer: outboxDrainPublisher{}})
	rows := []*po.MessageOutbox{
		outboxTestEvent(t, 1, 9, "mark_read"),
		outboxTestEvent(t, 2, 10, "mark_read"),
		outboxTestEvent(t, 3, 9, "mark_read"),
		outboxTestEvent(t, 4, 10, "mark_read"),
	}
	if err := store.dispatchPending(t.Context(), rows, "lease", time.Time{}); !errors.Is(err, lost) {
		t.Fatalf("lost lease: %v", err)
	}
	close(acks.ids)
	var got []uint64
	for id := range acks.ids {
		got = append(got, id)
	}
	if slices.Index(got, uint64(2)) >= slices.Index(got, uint64(4)) {
		t.Fatalf("reordered acknowledgments: %v", got)
	}
	slices.Sort(got)
	if !slices.Equal(got, []uint64{1, 2, 4}) {
		t.Fatalf("ack attempts: %v", got)
	}
}

type blockingOutboxPublisher struct {
	started chan string
	release chan struct{}
}

func (p *blockingOutboxPublisher) EnQueue(_ proto.Message, key string) (int32, int64, error) {
	p.started <- key
	<-p.release
	return 0, 0, nil
}

func TestOutboxLimitsDispatchAndCancelsWaiters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		publisher := &blockingOutboxPublisher{started: make(chan string, outboxBatchSize), release: make(chan struct{})}
		acks := &outboxAckRecorder{ids: make(chan uint64, outboxBatchSize)}
		store := NewStore(Dependencies{Outbox: acks, Producer: publisher})
		rows := []*po.MessageOutbox{}
		for i := 1; i <= outboxBatchSize; i++ {
			op := "mark_read"
			if i <= outboxDispatchConcurrency {
				op = "recall"
			}
			rows = append(rows, outboxTestEvent(t, uint64(i), uint64(i), op))
		}
		done := make(chan error, 1)
		claimedAt := time.Now()
		go func() { done <- store.dispatchPending(ctx, rows, "lease", claimedAt) }()
		synctest.Wait()
		started := len(publisher.started)
		cancel()
		close(publisher.release)
		err := <-done
		if !errors.Is(err, context.Canceled) || started != outboxDispatchConcurrency || len(publisher.started) != started {
			t.Fatalf("started=%d final=%d err=%v", started, len(publisher.started), err)
		}
	})
}

func TestOutboxInvalidEventIdentityStopsAtBadRow(t *testing.T) {
	acks := &outboxAckRecorder{ids: make(chan uint64, 3)}
	store := NewStore(Dependencies{Outbox: acks, Producer: outboxDrainPublisher{}})
	rows := []*po.MessageOutbox{
		outboxTestEvent(t, 1, 9, "mark_read"),
		outboxTestEvent(t, 2, 9, "mark_read"),
		outboxTestEvent(t, 3, 9, "mark_read"),
	}
	rows[1].EventId = 99
	if err := store.dispatchPending(t.Context(), rows, "lease", time.Time{}); err == nil || len(acks.ids) != 1 || <-acks.ids != 1 {
		t.Fatalf("invalid event allowed through: %v", err)
	}
}

type outboxRetryPublisher struct {
	failure error
	sent    []string
}

func (p *outboxRetryPublisher) EnQueue(message proto.Message, _ string) (int32, int64, error) {
	p.sent = append(p.sent, message.(*mq.MQMessage).MsgId)
	return 0, 0, p.failure
}

func TestOutboxBrokerFailureRetainsEventForRetry(t *testing.T) {
	publisher := &outboxRetryPublisher{failure: errors.New("broker unavailable")}
	acks := &outboxAckRecorder{ids: make(chan uint64, 4)}
	store := NewStore(Dependencies{Outbox: acks, Producer: publisher})
	rows := []*po.MessageOutbox{
		outboxTestEvent(t, 71, 9, "mark_read"),
		outboxTestEvent(t, 72, 9, "mark_read"),
	}
	err := store.dispatchPending(t.Context(), rows, "lease", time.Now())
	if !errors.Is(err, publisher.failure) || len(acks.ids) != 0 || !slices.Equal(publisher.sent, []string{"71"}) {
		t.Fatalf("dispatch after broker failure: %v, %v", publisher.sent, err)
	}
	publisher.failure = nil
	if err := store.dispatchPending(t.Context(), rows, "lease", time.Now()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(publisher.sent, []string{"71", "71", "72"}) || len(acks.ids) != 2 || <-acks.ids != 71 || <-acks.ids != 72 {
		t.Fatalf("retry lost identity or order: %v", publisher.sent)
	}
}

type restrictedOutboxMessages struct{ repo.MessageRepository }

func (restrictedOutboxMessages) Get(context.Context, uint64, uint64) (*pb.Message, error) {
	return &pb.Message{ConvId: 9, ConvType: 2, MsgSeq: 7, VisibilityScope: 1, Body: []byte("restricted")}, nil
}

func TestOutboxRejectsPublicOperationOnRestrictedMessage(t *testing.T) {
	s := &Store{Messages: restrictedOutboxMessages{}}
	notice := &mq.MsgNotification{ConvId: 9, MsgSeq: 7, Operation: msgwire.OperationType("update")}
	if _, err := s.loadNotificationMessage(t.Context(), notice); err == nil {
		t.Fatal("restricted body attached to public operation")
	}
}

func TestPrivateNotificationSeparatesSenderAndReceiver(t *testing.T) {
	m := &pb.Message{ConvId: 9, ConvType: 1, SenderUid: 10, ReceiverUid: 20, SenderName: "接收人备注", SenderAvatar: "avatar.png"}
	for _, operation := range []pb.MsgOperation{pb.MsgOperation_MSG_OPERATION_SEND, pb.MsgOperation_MSG_OPERATION_FORWARD, pb.MsgOperation_MSG_OPERATION_UPDATE} {
		views, err := notificationViews(&mq.MsgNotification{EventId: 7, ConvId: 9, Operation: operation}, m)
		if err != nil || len(views) != 2 || views[0].MsgId == views[1].MsgId {
			t.Fatalf("views %v %v", views, err)
		}
		for i, view := range views {
			body := view.Msg
			if operation == pb.MsgOperation_MSG_OPERATION_UPDATE {
				var tip pb.OperationTipMsg
				if err := sonic.Unmarshal(body.Body, &tip); err != nil {
					t.Fatal(err)
				}
				body = tip.Message
			}
			if !slices.Equal(view.TargetUids, []int64{int64(10 + i*10)}) || body.GetSenderName() != []string{"", "接收人备注"}[i] || body.GetSenderAvatar() != "avatar.png" {
				t.Fatalf("wrong recipient snapshot: %v %v", view, body)
			}
		}
	}
	if m.SenderName != "接收人备注" {
		t.Fatal("stored message mutated")
	}
}

func TestBatchForwardPrivateOutboxOmitsSenderView(t *testing.T) {
	notice := &mq.MsgNotification{EventId: 123, ConvId: 9, Operation: pb.MsgOperation_MSG_OPERATION_FORWARD, ExcludedUids: []int64{42}}
	message := &pb.Message{ConvId: 9, ConvType: 1, SenderUid: 42, ReceiverUid: 43, SenderName: "接收方备注"}
	views, err := notificationViews(notice, message)
	if err != nil || len(views) != 1 {
		t.Fatalf("views=%v err=%v", views, err)
	}
	if len(views[0].TargetUids) != 1 || views[0].TargetUids[0] != 43 || len(views[0].ExcludedUids) != 1 || views[0].ExcludedUids[0] != 42 {
		t.Fatal("sender exclusion lost or sender snapshot was published")
	}
}
