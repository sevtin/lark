package service

import (
	"context"
	"lark/pkg/constant"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
	"testing"

	"github.com/IBM/sarama"
	"github.com/RoaringBitmap/roaring/v2/roaring64"
	"google.golang.org/protobuf/proto"
)

type delivery struct{ count int }

func (d *delivery) Deliver(_ context.Context, message *mq.MQMessage, members *roaring64.Bitmap) error {
	if members.Contains(1<<63+5) && message.MsgId == "event" {
		d.count++
	}
	return nil
}

type capturedDelivery struct {
	message *mq.MQMessage
	members *roaring64.Bitmap
}

func (d *capturedDelivery) Deliver(_ context.Context, message *mq.MQMessage, members *roaring64.Bitmap) error {
	d.message, d.members = message, members
	return nil
}

func TestTargetedDeliveryDoesNotRequireMemberSnapshot(t *testing.T) {
	target := new(capturedDelivery)
	consumer := NewConsumer(target)
	targets := []int64{10, 20, 20, 0, -1}
	data, err := proto.Marshal(&mq.MQRelay{
		Message: &mq.MQMessage{MsgId: "targeted", Msg: &pb.Message{ConvId: 99}, TargetUids: targets, ExcludedUids: []int64{10}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := consumer.Handle(context.Background(), constant.KafkaTopicRelay, &sarama.ConsumerMessage{Key: []byte("99"), Value: data}); err != nil {
		t.Fatal(err)
	}
	if target.message == nil || target.message.MsgId != "targeted" || !target.members.Equals(roaring64.BitmapOf(20)) {
		t.Fatal("targeted delivery did not preserve its recipient scope")
	}
}

func TestTargetedDeliveryRejectsMixedRecipientFormats(t *testing.T) {
	target := new(capturedDelivery)
	bitmap, err := roaring64.BitmapOf(99).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	for _, envelope := range []*mq.MQRelay{
		{MemberBitmap: bitmap},
		{MemberVer: 1},
	} {
		envelope.Message = &mq.MQMessage{MsgId: "targeted", Msg: &pb.Message{ConvId: 99}, TargetUids: []int64{20}}
		data, err := proto.Marshal(envelope)
		if err != nil {
			t.Fatal(err)
		}
		record := &sarama.ConsumerMessage{Key: []byte("99"), Value: data}
		if err := NewConsumer(target).Handle(t.Context(), constant.KafkaTopicRelay, record); err == nil || target.message != nil {
			t.Fatal("targeted message accepted a member snapshot")
		}
	}
}

func TestDeliveryRejectsInvalidMemberBitmap(t *testing.T) {
	for _, bitmap := range [][]byte{nil, []byte("invalid bitmap")} {
		target := new(capturedDelivery)
		data, err := proto.Marshal(&mq.MQRelay{
			Message:      &mq.MQMessage{MsgId: "public", Msg: &pb.Message{ConvId: 99}},
			MemberBitmap: bitmap,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := NewConsumer(target).Handle(context.Background(), constant.KafkaTopicRelay, &sarama.ConsumerMessage{Key: []byte("99"), Value: data}); err == nil || target.message != nil {
			t.Fatal("message with an invalid member bitmap was delivered")
		}
	}
}

func TestRestrictedDeliveryRejectsPublicBitmap(t *testing.T) {
	target := new(capturedDelivery)
	bitmap, err := roaring64.BitmapOf(10, 20).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	data, err := proto.Marshal(&mq.MQRelay{
		Message: &mq.MQMessage{MsgId: "restricted", Msg: &pb.Message{
			ConvId: 99, ConvType: 2, VisibilityScope: 1,
		}},
		MemberBitmap: bitmap,
	})
	if err != nil {
		t.Fatal(err)
	}
	record := &sarama.ConsumerMessage{Key: []byte("99"), Value: data}
	if err := NewConsumer(target).Handle(t.Context(), constant.KafkaTopicRelay, record); err == nil || target.message != nil {
		t.Fatal("restricted message fell back to a public member bitmap")
	}
}

func TestPublicDeliveryExcludesUsersAndZero(t *testing.T) {
	target := new(capturedDelivery)
	bitmap, err := roaring64.BitmapOf(0, 10, 20, 30).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	data, err := proto.Marshal(&mq.MQRelay{
		Message:      &mq.MQMessage{MsgId: "public", Msg: &pb.Message{ConvId: 99}, ExcludedUids: []int64{10, 30, -1}},
		MemberBitmap: bitmap,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewConsumer(target).Handle(context.Background(), constant.KafkaTopicRelay, &sarama.ConsumerMessage{Key: []byte("99"), Value: data}); err != nil {
		t.Fatal(err)
	}
	if target.members == nil || !target.members.Equals(roaring64.BitmapOf(20)) {
		t.Fatal("public delivery retained excluded or invalid users")
	}
}

func TestPublicDeliveryRequiresMemberBitmap(t *testing.T) {
	target := new(capturedDelivery)
	data, err := proto.Marshal(&mq.MQRelay{Message: &mq.MQMessage{MsgId: "public", Msg: &pb.Message{ConvId: 99}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewConsumer(target).Handle(context.Background(), constant.KafkaTopicRelay, &sarama.ConsumerMessage{Key: []byte("99"), Value: data}); err == nil || target.message != nil {
		t.Fatal("public message without a member bitmap was delivered")
	}
}
func TestDecodeBroadcastRetains64BitUIDs(t *testing.T) {
	target := new(delivery)
	consumer := NewConsumer(target)
	bitmap, _ := roaring64.BitmapOf(1<<63 + 5).MarshalBinary()
	data, _ := proto.Marshal(&mq.MQRelay{Message: &mq.MQMessage{MsgId: "event", Msg: &pb.Message{ConvId: 99}}, MemberBitmap: bitmap})
	record := &sarama.ConsumerMessage{Key: []byte("99"), Value: data}
	if err := consumer.Handle(context.Background(), constant.KafkaTopicRelay, record); err != nil {
		t.Fatal(err)
	}
	if target.count != 1 {
		t.Fatal("64bit identity lost")
	}
	record.Key = []byte("100")
	if err := consumer.Handle(context.Background(), constant.KafkaTopicRelay, record); err == nil {
		t.Fatal("mismatched partition accepted")
	}
}
