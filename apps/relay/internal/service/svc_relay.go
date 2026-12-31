package service

import (
	"context"
	"fmt"
	"math"
	"strconv"

	"github.com/IBM/sarama"
	"github.com/RoaringBitmap/roaring/v2/roaring64"
	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"

	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

type Publisher interface {
	EnQueue(message proto.Message, key string) (int32, int64, error)
}

type Relay struct {
	members  *Members
	producer Publisher
}

func NewRelay(members *Members, producer Publisher) *Relay {
	return &Relay{members: members, producer: producer}
}

func (s *Relay) Handle(ctx context.Context, topic string, record *sarama.ConsumerMessage) error {
	envelope := new(mq.MQMessage)
	if err := proto.Unmarshal(record.Value, envelope); err != nil {
		return fmt.Errorf("decode relay input: %w", err)
	}
	m := envelope.Msg
	if topic != constant.KafkaTopicMsgStore || envelope.MsgId == "" || m == nil || m.ConvId == 0 || string(record.Key) != strconv.FormatUint(m.ConvId, 10) {
		return fmt.Errorf("invalid relay message or partition key")
	}
	// 系统私聊没有用户发送者，双方身份来自可信关系事件快照。
	directSender, directReceiver := m.SenderUid, m.ReceiverUid
	if m.ConvType == constant.ConversationTypePrivate && m.Source == pb.MsgSource_MSG_SOURCE_SYSTEM && m.SenderUid == 0 {
		tip := new(pb.OperationTipMsg)
		if err := sonic.Unmarshal(m.Body, tip); err != nil || tip.Operation != pb.MsgOperation_MSG_OPERATION_FRIEND_ESTABLISHED || tip.RelationTip.GetActor().GetUid() == 0 || len(tip.RelationTip.GetMembers()) != 1 {
			return fmt.Errorf("invalid private relation tip")
		}
		directSender = tip.RelationTip.Actor.Uid
		directReceiver = tip.RelationTip.Members[0].GetUid()
		if directReceiver == 0 || directSender == directReceiver {
			return fmt.Errorf("invalid friendship participants")
		}
	}
	if msgpolicy.RequiresAudience(m.ConvType, m.VisibilityScope) && len(envelope.TargetUids) == 0 {
		return fmt.Errorf("restricted relay message is missing its audience")
	}
	if m.ConvType == constant.ConversationTypePrivate && directReceiver > 0 && len(envelope.TargetUids) == 0 {
		if directSender > math.MaxInt64 || directReceiver > math.MaxInt64 {
			return fmt.Errorf("direct relay user ID exceeds target_uids range")
		}
		envelope.TargetUids = []int64{int64(directSender), int64(directReceiver)}
	}
	recipients := roaring64.New()
	var version uint64
	// 个人通知的接收范围已由outbox确定，包括失败结果；无需展开群。
	if m.ConvType == 0 && len(envelope.TargetUids) > 0 {
		for _, uid := range envelope.TargetUids {
			if uid > 0 {
				recipients.Add(uint64(uid))
			}
		}
	} else if m.ConvType == constant.ConversationTypePrivate && directReceiver > 0 {
		recipients.Add(directSender)
		recipients.Add(directReceiver)
	} else {
		if envelope.MemberVer == 0 {
			return fmt.Errorf("relay broadcast is missing its member version")
		}
		snapshot, err := s.members.Get(ctx, m.ConvId, envelope.MemberVer)
		if err != nil {
			return err
		}
		recipients = snapshot.bitmap.Clone()
		version = snapshot.version
	}
	if len(envelope.TargetUids) > 0 {
		targets := roaring64.New()
		for _, uid := range envelope.TargetUids {
			if uid > 0 {
				targets.Add(uint64(uid))
			}
		}
		recipients.And(targets)
	}
	for _, uid := range envelope.ExcludedUids {
		if uid > 0 {
			recipients.Remove(uint64(uid))
		}
	}
	recipients.Remove(0)
	if recipients.IsEmpty() {
		return nil
	}
	broadcast := &mq.MQRelay{Message: envelope}
	if len(envelope.TargetUids) > 0 {
		// 定向投递只携带校验后的目标名单，不能因省略 bitmap 而扩大接收范围。
		targets := envelope.TargetUids[:0]
		for _, uid := range envelope.TargetUids {
			if uid > 0 && recipients.Contains(uint64(uid)) {
				targets = append(targets, uid)
			}
		}
		envelope.TargetUids = targets
	} else {
		data, err := recipients.MarshalBinary()
		if err != nil {
			return fmt.Errorf("encode relay members: %w", err)
		}
		broadcast.MemberBitmap = data
		broadcast.MemberVer = version
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, _, err := s.producer.EnQueue(broadcast, string(record.Key))
	if err != nil {
		return fmt.Errorf("publish %s: %w", constant.KafkaTopicRelay, err)
	}
	return nil
}
