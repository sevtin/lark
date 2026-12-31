package service

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/IBM/sarama"
	"google.golang.org/protobuf/proto"

	"lark/pkg/constant"
	"lark/pkg/msgforward"
	event "lark/pkg/proto/pb_event"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

// forwardBatchCommitTimeout 是一批跨会话写入的最长事务执行时间。
const forwardBatchCommitTimeout = 30 * time.Second

func (s *Store) consumeForwardBatch(ctx context.Context, message *sarama.ConsumerMessage) error {
	batch := new(mq.MQBatchForwardBatch)
	if err := proto.Unmarshal(message.Value, batch); err != nil {
		return fmt.Errorf("decode forward write batch: %w", err)
	}
	if err := validateForwardBatch(batch, string(message.Key)); err != nil {
		return err
	}
	return s.applyForwardBatch(ctx, batch, s.writeForwardBatch)
}

func validateForwardBatch(batch *mq.MQBatchForwardBatch, key string) error {
	req := batch.GetForward()
	if req == nil || req.Uid <= 0 || req.ExpectedServerEpoch == "" || batch.EventId == 0 || !msgforward.ValidTaskID(batch.RequestUuid) || len(batch.Targets) > msgforward.BatchSize || batch.TargetCount == 0 || batch.TargetCount > msgforward.MaxTargets || key != strconv.FormatInt(req.Uid, 10)+":"+batch.RequestUuid {
		return fmt.Errorf("invalid forward write batch identity")
	}
	if err := msgforward.ValidateContent(req); err != nil {
		return err
	}
	if batch.SourceIndex >= msgforward.MaxSourceItems || (req.Mode == pb.ForwardMode_FORWARD_MODE_MERGED && batch.SourceIndex != 0) {
		return fmt.Errorf("invalid forward source index")
	}
	if req.Mode == pb.ForwardMode_FORWARD_MODE_INDIVIDUAL && len(req.Messages) != 1 && len(batch.Targets) > 0 {
		return fmt.Errorf("individual forward batch must contain one source")
	}
	seen := make(map[uint64]bool, len(batch.Targets))
	for _, target := range batch.Targets {
		if target == nil || target.ConvId == 0 || target.ConvType < 1 || target.ConvType > 3 || seen[target.ConvId] || target.MemberVer == 0 {
			return fmt.Errorf("invalid forward target snapshot")
		}
		seen[target.ConvId] = true
		if target.ConvType == 1 && target.ReceiverUid == 0 || target.ConvType != 1 && target.ReceiverUid != 0 {
			return fmt.Errorf("invalid forward target receiver")
		}
	}
	return nil
}

// 每批独立事务。失败只回滚本批，不阻断后续；末批处理结束后通知本人。
func (s *Store) applyForwardBatch(ctx context.Context, batch *mq.MQBatchForwardBatch, apply func(context.Context, *mq.MQBatchForwardBatch) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	writeCtx, cancel := context.WithTimeout(ctx, forwardBatchCommitTimeout)
	err := apply(writeCtx, batch)
	cancel()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slog.ErrorContext(ctx, "batch forward write failed; continuing", "request_uuid", batch.RequestUuid, "batch_index", batch.BatchIndex, "error", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !batch.LastBatch {
		return nil
	}
	now := uint64(s.nowMillis())
	body, err := proto.Marshal(&event.BatchForwardCompletedEvent{RequestUuid: batch.RequestUuid, TargetCount: batch.TargetCount, CompletedTs: now})
	if err != nil {
		return err
	}
	envelope := &mq.MQEvent{TargetUids: []uint64{uint64(batch.Forward.Uid)}, Event: &event.Event{EventId: batch.EventId, CreatedTs: now, ActorType: event.ActorType_ACTOR_TYPE_USER, OperatorUid: uint64(batch.Forward.Uid), EventType: event.EventType_EVENT_TYPE_BATCH_FORWARD_COMPLETED, Body: body}}
	if _, _, err := s.eventPublisher.EnQueueTopic(constant.KafkaTopicEvent, envelope, strconv.FormatUint(batch.EventId, 10)); err != nil {
		slog.ErrorContext(ctx, "batch forward completion publish failed", "request_uuid", batch.RequestUuid, "error", err)
		return nil
	}
	return nil
}
