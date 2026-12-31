package service

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/IBM/sarama"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	"lark/pkg/msgwire"
	mq "lark/pkg/proto/pb_mq"
)

const (
	// commandApplyTimeout 是单次消息命令写入尝试的超时。
	commandApplyTimeout = 15 * time.Second
	// commandRetryDelay 是消息命令写入失败后的重试间隔。
	commandRetryDelay = time.Second
)

// consumeCommand 按topic分发，未知topic返回错误，不按普通消息解析。
func (s *Store) consumeCommand(ctx context.Context, topic string, message *sarama.ConsumerMessage) error {
	switch topic {
	case constant.KafkaTopicMsg:
		return s.consumeMessageCommand(ctx, topic, message)
	case constant.KafkaTopicMsgBatchForward:
		return s.consumeForwardBatch(ctx, message)
	case constant.KafkaTopicMsgFunding:
		return s.consumeFunding(ctx, topic, message)
	default:
		return fmt.Errorf("unsupported msg_store topic: %s", topic)
	}
}

// consumeMessageCommand returns only after commit or durable rejection notification.
// A returned error stops consumption without acknowledging the failed message.
func (s *Store) consumeMessageCommand(ctx context.Context, topic string, message *sarama.ConsumerMessage) error {
	envelope := new(mq.MQMessage)
	if err := proto.Unmarshal(message.Value, envelope); err != nil {
		return fmt.Errorf("decode %s partition %d offset %d: %w", topic, message.Partition, message.Offset, err)
	}
	command, err := msgwire.DecodeCommand(envelope)
	if err != nil {
		return fmt.Errorf("decode message command: %w", err)
	}
	req, _, _ := msgpolicy.RequestOf(command)
	if string(message.Key) != strconv.FormatUint(req.GetConvId(), 10) {
		return fmt.Errorf("conversation key mismatch at partition %d offset %d", message.Partition, message.Offset)
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		attemptCtx, cancel := context.WithTimeout(ctx, commandApplyTimeout)
		err := s.Apply(attemptCtx, command)
		cancel()
		if err == nil {
			return nil
		}
		if status.Code(err) == codes.AlreadyExists && command.SystemTip {
			return fmt.Errorf("relation event identity conflict: %w", err)
		}
		if status.Code(err) == codes.AlreadyExists {
			if err = s.publishConflict(command); err == nil {
				return nil
			}
		}
		slog.Error("message command retry", "partition", message.Partition, "offset", message.Offset, "error", err)
		timer := time.NewTimer(commandRetryDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (s *Store) publishConflict(command *mq.MsgCommand) error {
	req, operation, uuid := msgpolicy.RequestOf(command)
	notice := &mq.MsgNotification{
		EventId:     uint64(xsnowflake.NewSnowflakeID()),
		ConvId:      req.GetConvId(),
		Uid:         req.GetUid(),
		ActorUid:    req.GetUid(),
		Operation:   msgwire.OperationType(operation),
		RequestUuid: uuid,
		Code:        constant.MSG_RESULT_CONFLICT,
		Msg:         "请求幂等号已用于其他载荷",
	}
	envelope, err := msgwire.Notification(notice, nil)
	if err != nil {
		return err
	}
	_, _, err = s.producer.EnQueue(envelope, strconv.FormatUint(req.GetConvId(), 10))
	return err
}
