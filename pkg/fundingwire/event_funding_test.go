package fundingwire

import (
	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
	"math"
	"strings"
	"testing"
)

func TestFundingRoundTripPreservesIntegersAndServerPolicy(t *testing.T) {
	c := &mq.FundingConversation{ConvId: 30, ConvType: 1, SenderUid: 10, ReceiverUid: 20, MemberVer: 1, SenderName: "payer"}
	e, err := New(99, 88, "epoch", c, &pb.TransferMsg{EventId: 99, TransferId: 88, SenderUid: 10, ReceiverUid: 20, AssetType: 1, Currency: "CNY", Amount: math.MaxInt64, CreatedTs: 1000, ExpiresTs: 2000})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := Encode(e, "funding")
	if err != nil {
		t.Fatal(err)
	}
	decoded := new(mq.MQFundingEvent)
	if err := Decode(encoded, decoded, "funding"); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(e, decoded) {
		t.Fatal("immutable snapshot changed")
	}
	first, _ := Hash(e)
	second, _ := Hash(decoded)
	if first != second || len(first) != 64 {
		t.Fatal("unstable snapshot hash")
	}
	m, err := Message(decoded)
	if err != nil {
		t.Fatal(err)
	}
	if m.Source != pb.MsgSource_MSG_SOURCE_USER || m.ConvId != 30 || m.SenderUid != 10 || m.ReceiverUid != 20 || m.MsgSeq != 0 || m.SrvMsgId != 0 {
		t.Fatalf("producer controlled server policy: %v", m)
	}
	var body struct {
		Amount string `json:"amount"`
	}
	if err := sonic.Unmarshal(m.Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Amount != "9223372036854775807" {
		t.Fatal("lost money precision")
	}
	if err := Decode(encoded, new(mq.MQEvent), "event"); err == nil {
		t.Fatal("mixed routes accepted")
	}
}
func TestFundingFactsCannotChangeRoutingOrIdentity(t *testing.T) {
	e, err := New(99, 88, "epoch", &mq.FundingConversation{ConvId: 30, ConvType: 1, SenderUid: 10, ReceiverUid: 20, MemberVer: 1}, &pb.TransferReceivedMsg{EventId: 99, TransferId: 88, SenderUid: 10, ReceiverUid: 20, AssetType: 1, Currency: "CNY", Amount: 100, ReceivedTs: 1000})
	if err != nil {
		t.Fatal(err)
	}
	m, err := Message(e)
	if err != nil || m.Source != pb.MsgSource_MSG_SOURCE_SYSTEM || m.SenderUid != 10 || m.ReceiverUid != 20 {
		t.Fatalf("receipt lost private routing: %v %v", m, err)
	}
	for _, mutate := range []func(*mq.MQFundingEvent){
		func(x *mq.MQFundingEvent) { x.RequestUuid = strings.ToUpper(x.RequestUuid) },
		func(x *mq.MQFundingEvent) { x.Conversation.ReceiverUid = 30 },
		func(x *mq.MQFundingEvent) { x.GetTransferReceived().Amount = 0 },
		func(x *mq.MQFundingEvent) { x.GetTransferReceived().Currency = "USD" },
		func(x *mq.MQFundingEvent) { x.BizId++ },
		func(x *mq.MQFundingEvent) { x.Conversation.ConvType = 3 },
	} {
		copy := proto.Clone(e).(*mq.MQFundingEvent)
		mutate(copy)
		if Validate(copy) == nil {
			t.Fatal("invalid committed fact accepted")
		}
	}
}

func TestGroupFundingAudienceAndExclusiveScope(t *testing.T) {
	for _, selected := range []bool{false, true} {
		receiver, receiverType, count := uint64(0), pb.RedEnvelopeReceiverType(2), uint32(3)
		if selected {
			receiver, receiverType, count = 20, 3, 1
		}
		c := &mq.FundingConversation{ConvId: 40, ConvType: 2, SenderUid: 10, ReceiverUid: receiver, MemberVer: 2}
		paid, err := New(99, 88, "epoch", c, &pb.RedEnvelopeMsg{EventId: 99, EnvelopeId: 88, SenderUid: 10, AssetType: 1, Currency: "CNY", EnvelopeType: 1, ReceiverType: receiverType, TotalCount: count, PaidTs: 1000, ExpiresTs: 2000})
		if err != nil {
			t.Fatal(err)
		}
		card, err := Message(paid)
		if err != nil || card.VisibilityScope != 0 || len(Audience(paid)) != 0 {
			t.Fatalf("group card should be shared: %v %v", card, err)
		}
		returned, err := New(100, 88, "epoch", c, &pb.RedEnvelopeRefundMsg{EventId: 100, EnvelopeId: 88, SenderUid: 10, AssetType: 1, Currency: "CNY", RefundedAmount: 100, RefundedCount: count, FinishedTs: 2001})
		if err != nil {
			t.Fatal(err)
		}
		audience := Audience(returned)
		if len(audience) != 1 || audience[0] != 10 {
			t.Fatalf("refund disclosed outside sender: %v", audience)
		}
		if selected {
			paid.GetEnvelopePaid().TotalCount = 2
			if Validate(paid) == nil {
				t.Fatal("exclusive packet accepted multiple shares")
			}
		}
	}
}
