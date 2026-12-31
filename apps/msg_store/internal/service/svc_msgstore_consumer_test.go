package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/IBM/sarama"
	"google.golang.org/protobuf/proto"

	"lark/pkg/constant"
	"lark/pkg/fundingwire"
	"lark/pkg/msgwire"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func TestConsumerDispatchesByTopic(t *testing.T) {
	store := new(Store)
	for _, tc := range []struct {
		topic string
		want  string
	}{
		{constant.KafkaTopicMsg, "decode " + constant.KafkaTopicMsg},
		{constant.KafkaTopicMsgBatchForward, "decode forward write batch"},
		{constant.KafkaTopicMsgFunding, "decode committed funding event"},
		{"UNSUPPORTED_TOPIC", "unsupported msg_store topic"},
	} {
		t.Run(tc.topic, func(t *testing.T) {
			err := store.consumeCommand(t.Context(), tc.topic, &sarama.ConsumerMessage{Value: []byte{0xff}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want topic-specific failure containing %q", err, tc.want)
			}
		})
	}
}

func TestFundingConsumerChecksRoutingAndSessionBeforeDatabaseWrite(t *testing.T) {
	event, err := fundingwire.New(99, 88, "test-epoch", &mq.FundingConversation{
		ConvId: 8, ConvType: constant.ConversationTypePrivate, SenderUid: 42, ReceiverUid: 43, MemberVer: 1,
	}, &pb.TransferMsg{
		EventId: 99, TransferId: 88, SenderUid: 42, ReceiverUid: 43,
		Amount: 100, Currency: constant.WalletCurrency, AssetType: pb.WalletAssetType(constant.WalletAssetCurrency),
		CreatedTs: 1000, ExpiresTs: 2000,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := proto.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	store := new(Store)
	record := &sarama.ConsumerMessage{Key: []byte("wrong-conversation"), Value: raw}
	if err := store.consumeCommand(t.Context(), constant.KafkaTopicMsgFunding, record); err == nil || !strings.Contains(err.Error(), "funding conversation key mismatch") {
		t.Fatalf("routing mismatch: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	record.Key = []byte("8")
	// 未提供数据库或并发名额，取消必须在访问数据库之前返回。
	if err := store.consumeCommand(ctx, constant.KafkaTopicMsgFunding, record); !errors.Is(err, context.Canceled) {
		t.Fatalf("session cancellation: %v", err)
	}
}

func TestConsumerReturnsDecodeAndRoutingFailures(t *testing.T) {
	store := new(Store)
	if err := store.consumeCommand(context.Background(), constant.KafkaTopicMsg, &sarama.ConsumerMessage{Value: []byte{0xff}}); err == nil {
		t.Fatal("decode failure was swallowed; consumer would acknowledge a bad message")
	}
	message := testCommandMessage(t)
	message.Key = []byte("other-conversation")
	if err := store.consumeCommand(context.Background(), constant.KafkaTopicMsg, message); err == nil {
		t.Fatal("conversation routing mismatch was ignored")
	}
}

func TestConsumerHonorsCancelledSessionBeforeDatabaseWrite(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// No DB is supplied: cancelled work must return before attempting persistence.
	store := new(Store)
	if err := store.consumeCommand(ctx, constant.KafkaTopicMsg, testCommandMessage(t)); !errors.Is(err, context.Canceled) {
		t.Fatalf("did not propagate session cancellation: %v", err)
	}
}

func testCommandMessage(t *testing.T) *sarama.ConsumerMessage {
	t.Helper()
	envelope, err := msgwire.Command(&mq.MsgCommand{Operation: &mq.MsgCommand_Send{Send: &pb.SendReq{
		Uid: 42, ConvId: 8, CliMsgId: "550e8400-e29b-41d4-a716-446655440000", MsgType: pb.MsgType_MSG_TYPE_TEXT, Body: `{"content":"hi"}`,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := proto.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	return &sarama.ConsumerMessage{Topic: constant.KafkaTopicMsg, Key: []byte("8"), Value: raw}
}
