package service

import (
	"context"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"lark/apps/internal/funding/testutil"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/fundingwire"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
	"sync"
	"testing"
)

type fundingTestSequence struct{}

func (fundingTestSequence) NextAfter(_ context.Context, _ string, after int64) (int64, error) {
	return after + 3, nil
}
func TestIntegrationFundingMessageIdempotency(t *testing.T) {
	f := testutil.New(t, "schema_message.sql", "schema_message_relation.sql")
	if err := f.DB.Exec("INSERT INTO service_state(id,epoch) VALUES(1,'funding-test')").Error; err != nil {
		t.Fatal(err)
	}
	s := NewStore(Dependencies{DB: f.DB, Heads: repo.NewMessageCommitHeadRepository(f.DB), State: repo.NewServiceStateRepository(f.DB), Messages: repo.NewMessageRepository(f.DB), Receipts: repo.NewMessageRequestReceiptRepository(f.DB), Rules: repo.NewMessageUserRuleRepository(f.DB), Reads: repo.NewMessageReadStateRepository(f.DB), Counts: query.NewMessageCountQuery(f.DB), Outbox: repo.NewMessageOutboxRepository(f.DB), Changes: repo.NewMessageChangeRepository(f.DB), SyncPending: repo.NewConversationSyncPendingRepository(f.DB), Sequences: &Sequences{Messages: fundingTestSequence{}, Events: fundingTestSequence{}}})
	frame, err := fundingwire.New(99, 88, "funding-test", &mq.FundingConversation{ConvId: 30, ConvType: 1, SenderUid: 10, ReceiverUid: 20, MemberVer: 1, SenderName: "payer"}, &pb.TransferMsg{EventId: 99, TransferId: 88, SenderUid: 10, ReceiverUid: 20, AssetType: 1, Currency: "CNY", Amount: 100, CreatedTs: 1000, ExpiresTs: 2000})
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			errs <- s.ApplyFunding(t.Context(), proto.Clone(frame).(*mq.MQFundingEvent))
		}()
	}
	group.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"message", "message_request_receipt", "message_outbox", "message_change"} {
		if n := f.Count(t, table); n != 1 {
			t.Fatalf("%s rows=%d", table, n)
		}
	}
	changed := proto.Clone(frame).(*mq.MQFundingEvent)
	changed.GetTransferPaid().Amount++
	if err := s.ApplyFunding(t.Context(), changed); status.Code(err) != codes.AlreadyExists {
		t.Fatalf("conflicting immutable content: %v", err)
	}
	changed = proto.Clone(frame).(*mq.MQFundingEvent)
	changed.ServerEpoch = "different"
	if err := s.ApplyFunding(t.Context(), changed); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("wrong epoch: %v", err)
	}
	if f.Count(t, "message") != 1 {
		t.Fatal("invalid or duplicate funding notification inserted")
	}
}
