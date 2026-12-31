package eventwire

import (
	"context"
	"fmt"
	"strconv"

	"google.golang.org/protobuf/proto"

	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	event "lark/pkg/proto/pb_event"
	mq "lark/pkg/proto/pb_mq"
	"lark/pkg/utils"
)

type Publisher interface {
	EnQueueTopic(topic string, message proto.Message, key string) (int32, int64, error)
}

type Notifier interface {
	Send(ctx context.Context, targets []uint64, actorUID uint64, kind event.EventType, body proto.Message) error
}

type Sender struct {
	producer  Publisher
	newID     func() uint64
	nowMillis func() int64
}

func NewSender(producer Publisher) *Sender {
	return &Sender{producer: producer, newID: func() uint64 { return uint64(xsnowflake.NewSnowflakeID()) }, nowMillis: utils.NowMillis}
}

// Send 在业务提交后尝试发送一次；失败由调用者记录，列表查询负责恢复。
func (s *Sender) Send(ctx context.Context, targets []uint64, actorUID uint64, kind event.EventType, body proto.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if actorUID == 0 {
		return fmt.Errorf("event actor UID is zero")
	}
	if body == nil || !body.ProtoReflect().IsValid() {
		return fmt.Errorf("event body is nil")
	}
	data, err := proto.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode event body: %w", err)
	}
	message := &mq.MQEvent{TargetUids: targets, Event: &event.Event{
		EventId: s.newID(), CreatedTs: uint64(s.nowMillis()), ActorType: event.ActorType_ACTOR_TYPE_USER,
		OperatorUid: actorUID, EventType: kind, Body: data,
	}}
	key := strconv.FormatUint(message.Event.EventId, 10)
	if err := validate(message, []byte(key)); err != nil {
		return err
	}
	if _, _, err := s.producer.EnQueueTopic(constant.KafkaTopicEvent, message, key); err != nil {
		return fmt.Errorf("publish %s: %w", constant.KafkaTopicEvent, err)
	}
	return nil
}
