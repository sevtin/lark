package service

import (
	"github.com/IBM/sarama"
	"google.golang.org/protobuf/proto"
	"lark/pkg/constant"
	"lark/pkg/fundingwire"
	"lark/pkg/msgwire"
	mq "lark/pkg/proto/pb_mq"
	msg "lark/pkg/proto/pb_msg"
	"testing"
)

func TestFundingCardsAndSystemFactsPreservePrivateRecipients(t *testing.T) {
	facts := []proto.Message{
		&msg.RedEnvelopeMsg{EventId: 99, EnvelopeId: 88, SenderUid: 10, AssetType: 1, Currency: "CNY", EnvelopeType: 1, ReceiverType: 1, TotalCount: 1, PaidTs: 1000, ExpiresTs: 2000},
		&msg.RedEnvelopeClaimMsg{EventId: 99, ClaimId: 88, EnvelopeId: 77, SenderUid: 10, ReceiverUid: 20, AssetType: 1, Currency: "CNY", Amount: 100, ClaimedTs: 1000},
		&msg.RedEnvelopeRefundMsg{EventId: 99, EnvelopeId: 88, SenderUid: 10, AssetType: 1, Currency: "CNY", RefundedAmount: 100, RefundedCount: 1, FinishedTs: 1000},
		&msg.TransferMsg{EventId: 99, TransferId: 88, SenderUid: 10, ReceiverUid: 20, AssetType: 1, Currency: "CNY", Amount: 100, CreatedTs: 1000, ExpiresTs: 2000},
		&msg.TransferReceivedMsg{EventId: 99, TransferId: 88, SenderUid: 10, ReceiverUid: 20, AssetType: 1, Currency: "CNY", Amount: 100, ReceivedTs: 1000},
		&msg.TransferRefundMsg{EventId: 99, TransferId: 88, SenderUid: 10, ReceiverUid: 20, AssetType: 1, Currency: "CNY", Amount: 100, RefundType: 2, RefundRequestedTs: 900, RefundedTs: 1000},
	}
	for _, fact := range facts {
		frame, err := fundingwire.New(99, 88, "epoch", &mq.FundingConversation{ConvId: 30, ConvType: 1, SenderUid: 10, ReceiverUid: 20, MemberVer: 1}, fact)
		if err != nil {
			t.Fatal(err)
		}
		committed, err := fundingwire.Message(frame)
		if err != nil {
			t.Fatal(err)
		}
		envelope, err := msgwire.Notification(&mq.MsgNotification{EventId: 100, ConvId: 30, Operation: msg.MsgOperation_MSG_OPERATION_SEND, RequestUuid: frame.RequestUuid, MemberVer: 1}, committed)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := proto.Marshal(envelope)
		if err != nil {
			t.Fatal(err)
		}
		publisher := new(capturePublisher)
		relay := &Relay{producer: publisher}
		if err := relay.Handle(t.Context(), constant.KafkaTopicMsgStore, &sarama.ConsumerMessage{Key: []byte("30"), Value: raw}); err != nil {
			t.Fatal(err)
		}
		delivered := publisher.message.Message
		if delivered.MsgId != envelope.MsgId || delivered.Msg.MsgType != committed.MsgType || delivered.Msg.Source != committed.Source || len(delivered.TargetUids) != 2 || delivered.TargetUids[0] != 10 || delivered.TargetUids[1] != 20 {
			t.Fatalf("funding type/route changed: %v", delivered)
		}
	}
}
