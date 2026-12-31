package service

import (
	"context"
	"encoding/binary"
	"fmt"
	"strconv"

	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"

	"github.com/IBM/sarama"
	"github.com/RoaringBitmap/roaring/v2/roaring64"
	"google.golang.org/protobuf/proto"
)

// Delivery 只向当前 gateway 连接投递；members 为消费层确定的有效接收范围。
// 消费成功表示已接纳到在线连接队列，不代表网络送达或已读。
type Delivery interface {
	Deliver(ctx context.Context, message *mq.MQMessage, members *roaring64.Bitmap) error
}
type Consumer struct{ delivery Delivery }

func NewConsumer(delivery Delivery) *Consumer { return &Consumer{delivery: delivery} }
func (s *Consumer) Handle(ctx context.Context, topic string, record *sarama.ConsumerMessage) error {
	if topic != constant.KafkaTopicRelay {
		return fmt.Errorf("unexpected gateway topic %s", topic)
	}
	envelope := new(mq.MQRelay)
	if err := proto.Unmarshal(record.Value, envelope); err != nil {
		return fmt.Errorf("decode relay broadcast: %w", err)
	}
	message := envelope.Message
	if message == nil || message.Msg == nil || message.MsgId == "" || message.Msg.ConvId == 0 || string(record.Key) != strconv.FormatUint(message.Msg.ConvId, 10) {
		return fmt.Errorf("invalid gateway broadcast")
	}
	if msgpolicy.RequiresAudience(message.Msg.ConvType, message.Msg.VisibilityScope) && len(message.TargetUids) == 0 {
		return fmt.Errorf("restricted gateway broadcast is missing its audience")
	}
	bitmap := roaring64.New()
	if len(message.TargetUids) > 0 {
		if len(envelope.MemberBitmap) != 0 || envelope.MemberVer != 0 {
			return fmt.Errorf("targeted gateway broadcast contains a member snapshot")
		}
		// 定向目标名单已由 relay 校验。
		for _, uid := range message.TargetUids {
			if uid > 0 {
				bitmap.Add(uint64(uid))
			}
		}
	} else {
		members, err := decodeMemberBitmap(envelope.MemberBitmap)
		if err != nil {
			return fmt.Errorf("decode gateway member bitmap: %w", err)
		}
		bitmap = members
	}
	bitmap.Remove(0)
	for _, uid := range message.ExcludedUids {
		if uid > 0 {
			bitmap.Remove(uint64(uid))
		}
	}
	return s.delivery.Deliver(ctx, message, bitmap)
}

func decodeMemberBitmap(data []byte) (*roaring64.Bitmap, error) {
	// roaring64 按前 8 字节的容器数量分配内存；每个容器至少还需 4 字节的高位 key。
	// 先约束数量与载荷长度，避免损坏消息触发越界分配或 panic。
	if len(data) < 8 || binary.LittleEndian.Uint64(data[:8]) > uint64((len(data)-8)/4) {
		return nil, fmt.Errorf("invalid roaring64 container count or header")
	}
	bitmap := roaring64.New()
	if err := bitmap.UnmarshalBinary(data); err != nil {
		return nil, err
	}
	if err := bitmap.Validate(); err != nil {
		return nil, err
	}
	return bitmap, nil
}
