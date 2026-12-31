package funding_test

import (
	"errors"
	"google.golang.org/protobuf/proto"
	"lark/apps/internal/funding"
	"lark/apps/internal/funding/testutil"
	"lark/domain/po"
	"lark/pkg/constant"
	"lark/pkg/fundingwire"
	mq "lark/pkg/proto/pb_mq"
	msg "lark/pkg/proto/pb_msg"
	"testing"
)

type broker struct {
	fail  bool
	calls int
	event uint64
}

func (b *broker) EnQueueTopic(topic string, message proto.Message, key string) (int32, int64, error) {
	if topic != constant.KafkaTopicMsgFunding || key != "30" {
		return 0, 0, errors.New("invalid topic/key")
	}
	e, ok := message.(*mq.MQFundingEvent)
	if !ok {
		return 0, 0, errors.New("ordinary message sent to funding topic")
	}
	b.calls++
	if b.event != 0 && e.EventId != b.event {
		return 0, 0, errors.New("retry changed event identity")
	}
	b.event = e.EventId
	if b.fail {
		return 0, 0, errors.New("broker result unknown")
	}
	return 0, 0, nil
}
func TestIntegrationOutboxRetriesBrokerAndRejectsStaleToken(t *testing.T) {
	f := testutil.New(t)
	ctx := t.Context()
	frame, err := fundingwire.New(99, 88, "funding-test", &mq.FundingConversation{ConvId: 30, ConvType: 1, SenderUid: 10, ReceiverUid: 20, MemberVer: 1}, &msg.TransferMsg{EventId: 99, TransferId: 88, SenderUid: 10, ReceiverUid: 20, AssetType: 1, Currency: "CNY", Amount: 100, CreatedTs: 1000, ExpiresTs: 2000})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := fundingwire.Encode(frame, "funding")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.DB.Create(&po.WalletOutbox{EventID: 99, EventType: constant.WalletEventTransferPay, BizID: 88, Payload: payload}).Error; err != nil {
		t.Fatal(err)
	}
	publisher := &broker{fail: true}
	dispatcher := funding.NewDispatcher(f.DB, f.Outbox, publisher)
	if err := dispatcher.DispatchOnce(ctx, []uint32{constant.WalletEventTransferPay}); err == nil {
		t.Fatal("unknown publish result acknowledged")
	}
	var state uint32
	f.DB.Table("wallet_outbox").Select("delivery_status").Where("event_id=99").Scan(&state)
	if state != 0 {
		t.Fatal("failed publication removed obligation")
	}
	if err := f.DB.Exec("UPDATE wallet_outbox SET available_ts=0 WHERE event_id=99").Error; err != nil {
		t.Fatal(err)
	}
	publisher.fail = false
	if err := dispatcher.DispatchOnce(ctx, []uint32{constant.WalletEventTransferPay}); err != nil {
		t.Fatal(err)
	}
	if publisher.calls != 2 {
		t.Fatalf("publish calls=%d", publisher.calls)
	}
	f.DB.Table("wallet_outbox").Select("delivery_status").Where("event_id=99").Scan(&state)
	if state != 1 {
		t.Fatal("confirmed publication not acknowledged")
	}
	if err := f.Outbox.Retry(ctx, 99, []byte("stale"), 0, true); err != nil {
		t.Fatal(err)
	}
	f.DB.Table("wallet_outbox").Select("delivery_status").Where("event_id=99").Scan(&state)
	if state != 1 {
		t.Fatal("stale worker rewrote acknowledged event")
	}
}
