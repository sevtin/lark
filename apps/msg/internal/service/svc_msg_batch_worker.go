package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/IBM/sarama"
	"google.golang.org/protobuf/proto"

	"lark/pkg/constant"
	"lark/pkg/msgforward"
	"lark/pkg/msgpolicy"
	"lark/pkg/proto/dto_user"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
	user "lark/pkg/proto/pb_user"
)

// forwardBatchTimeout 限制一次批量权限查询的执行时间。
const forwardBatchTimeout = 30 * time.Second

type BatchPublisher interface {
	EnQueueTopic(topic string, message proto.Message, key string) (int32, int64, error)
}

// consumeForwardTask 无额外进度存储。批次按同一分区顺序发布，失败批次不阻断后续。
func (s *msgService) consumeForwardTask(ctx context.Context, topic string, message *sarama.ConsumerMessage) error {
	task := new(mq.MQBatchForwardTask)
	if err := proto.Unmarshal(message.Value, task); err != nil {
		return fmt.Errorf("decode batch forward task: %w", err)
	}
	if topic != constant.KafkaTopicMsgForwardTask || task.Forward == nil || task.Forward.Uid <= 0 || task.EventId == 0 || !msgforward.ValidTaskID(task.RequestUuid) || string(message.Key) != strconv.FormatInt(task.Forward.Uid, 10)+":"+task.RequestUuid {
		return fmt.Errorf("invalid batch forward task identity")
	}
	if err := msgforward.ValidateContent(task.Forward); err != nil {
		return err
	}
	targets, err := msgforward.DecodeTargets(base64.StdEncoding.EncodeToString(task.TargetsGzip))
	if err != nil {
		return fmt.Errorf("decode batch forward targets: %w", err)
	}
	profile, err := s.batchSender(ctx, task.Forward)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slog.ErrorContext(ctx, "batch forward preparation failed", "request_uuid", task.RequestUuid, "error", err)
		// 即使全任务无法准备，也投递空末批，让写入端按同一路径通知结束。
		if publishErr := s.publishForwardBatch(task, &mq.MQBatchForwardBatch{LastBatch: true, TargetCount: uint32(len(targets))}); publishErr != nil {
			slog.ErrorContext(ctx, "empty final forward batch publication failed", "request_uuid", task.RequestUuid, "error", publishErr)
		}
		return nil
	}
	contents := []*mq.BatchForwardContent{task.Forward}
	if task.Forward.Mode == pb.ForwardMode_FORWARD_MODE_INDIVIDUAL {
		contents = make([]*mq.BatchForwardContent, 0, len(task.Forward.Messages))
		for _, source := range task.Forward.Messages {
			content := &mq.BatchForwardContent{
				Uid:                 task.Forward.Uid,
				SessionId:           task.Forward.SessionId,
				ExpectedServerEpoch: task.Forward.ExpectedServerEpoch,
				Mode:                task.Forward.Mode,
				Messages:            []*pb.Message{source},
			}
			contents = append(contents, content)
		}
	}
	batchIndex := uint32(0)
	for sourceIndex, content := range contents {
		msgType := pb.MsgType_MSG_TYPE_MERGE_FORWARD
		if content.Mode == pb.ForwardMode_FORWARD_MODE_INDIVIDUAL {
			msgType = content.Messages[0].MsgType
		}
		for start := 0; start < len(targets); start += msgforward.BatchSize {
			if err := ctx.Err(); err != nil {
				return err
			}
			end := min(start+msgforward.BatchSize, len(targets))
			batch := &mq.MQBatchForwardBatch{
				Forward:     content,
				SourceIndex: uint32(sourceIndex),
				LastBatch:   sourceIndex == len(contents)-1 && end == len(targets),
				TargetCount: uint32(len(targets)),
				BatchIndex:  batchIndex,
			}
			batchIndex++
			batchCtx, cancel := context.WithTimeout(ctx, forwardBatchTimeout)
			batch.Targets, err = s.prepareForwardBatch(batchCtx, task.Forward.Uid, targets[start:end], profile, msgType)
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				slog.ErrorContext(ctx, "batch forward permission query failed", "request_uuid", task.RequestUuid, "batch_index", batch.BatchIndex, "error", err)
			}
			if err := s.publishForwardBatch(task, batch); err != nil {
				slog.ErrorContext(ctx, "batch forward publication failed; continuing", "request_uuid", task.RequestUuid, "batch_index", batch.BatchIndex, "error", err)
			}
		}
	}
	return ctx.Err()
}
func (s *msgService) publishForwardBatch(task *mq.MQBatchForwardTask, batch *mq.MQBatchForwardBatch) error {
	if batch.Forward == nil {
		batch.Forward = task.Forward
	}
	batch.RequestUuid = task.RequestUuid
	batch.EventId = task.EventId
	key := strconv.FormatInt(task.Forward.Uid, 10) + ":" + task.RequestUuid
	if _, _, err := s.batchPublisher.EnQueueTopic(constant.KafkaTopicMsgBatchForward, batch, key); err != nil {
		return fmt.Errorf("publish batch forward writes: %w", err)
	}
	return nil
}
func (s *msgService) batchSender(ctx context.Context, req *mq.BatchForwardContent) (*dto_user.UserDisplay, error) {
	epoch, err := s.state.Epoch(ctx)
	if err != nil {
		return nil, err
	}
	if epoch != req.ExpectedServerEpoch {
		return nil, fmt.Errorf("batch forward server epoch changed")
	}
	resp, err := s.users.SenderDisplay(ctx, &user.SenderDisplayReq{Uid: req.Uid})
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.Code != 0 || resp.GetData().GetUid() != req.Uid {
		return nil, fmt.Errorf("batch forward sender display mismatch")
	}
	return resp.Data, nil
}
func (s *msgService) prepareForwardBatch(ctx context.Context, uid int64, targets []msgforward.Target, profile *dto_user.UserDisplay, msgType pb.MsgType) ([]*mq.BatchForwardTarget, error) {
	access, err := s.routing.BatchSendAccess(ctx, uid, targets)
	if err != nil {
		return nil, err
	}
	result := make([]*mq.BatchForwardTarget, 0, len(targets))
	for _, target := range targets {
		snapshot := access[target.ConvID]
		if snapshot == nil || !msgpolicy.CanSend(snapshot, msgType) {
			continue
		}
		sender := senderCommand(snapshot, profile)
		result = append(result, &mq.BatchForwardTarget{ConvId: target.ConvID, ConvType: target.ConvType, MemberVer: sender.MemberVer, ReceiverUid: sender.ReceiverUid, SenderName: sender.SenderName, SenderAvatar: sender.SenderAvatar})
	}
	return result, nil
}
