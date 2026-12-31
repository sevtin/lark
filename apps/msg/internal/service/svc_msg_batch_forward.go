package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"lark/pkg/constant"
	"lark/pkg/msgforward"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func (s *msgService) BatchForward(ctx context.Context, req *pb.BatchForwardReq) (*pb.BatchForwardResp, error) {
	resp := new(pb.BatchForwardResp)
	if err := requireUID(req); err != nil {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = err.Error()
		return resp, nil
	}
	targets, err := msgforward.DecodeTargets(req.TargetsGzip)
	if err != nil {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = err.Error()
		return resp, nil
	}
	epoch, err := s.state.Epoch(ctx)
	if err != nil {
		return nil, storageError(err)
	}
	if req.ExpectedServerEpoch != epoch {
		resp.Code = constant.MSG_RESULT_EPOCH_CHANGED
		resp.Msg = "服务端数据代次不匹配"
		return resp, nil
	}
	messages, code, message, err := s.resolveForwardItems(ctx, req.Uid, req.Items)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		resp.Code = code
		resp.Msg = message
		return resp, nil
	}
	messages, err = prepareForwardMessages(req.Mode, messages)
	if err != nil {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = err.Error()
		return resp, nil
	}
	compressed, err := base64.StdEncoding.Strict().DecodeString(req.TargetsGzip)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid gzip target encoding")
	}
	taskID := strings.ToLower(req.RequestUuid)
	task := &mq.MQBatchForwardTask{
		Forward: &mq.BatchForwardContent{
			Uid:                 req.Uid,
			SessionId:           req.SessionId,
			Messages:            messages,
			Mode:                req.Mode,
			Title:               req.Title,
			ExpectedServerEpoch: req.ExpectedServerEpoch,
		},
		TargetsGzip: compressed, RequestUuid: taskID, EventId: s.newID(),
	}
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	key := strconv.FormatInt(req.Uid, 10) + ":" + taskID
	if _, _, err := s.batchPublisher.EnQueueTopic(constant.KafkaTopicMsgForwardTask, task, key); err != nil {
		return nil, status.Error(codes.Unavailable, "Kafka任务确认失败，结果可能未知；请使用原幂等号重试")
	}
	resp.Data = &pb.BatchForwardData{RequestUuid: taskID, Accepted: true, TargetCount: uint32(len(targets))}
	return resp, nil
}

// 留出目标gzip及协议开销，保证任务小于3MiB的MQ消息上限。
const maxForwardSourceBytes = 512 * 1024

func prepareForwardMessages(mode pb.ForwardMode, messages []*pb.Message) ([]*pb.Message, error) {
	if mode != pb.ForwardMode_FORWARD_MODE_INDIVIDUAL && mode != pb.ForwardMode_FORWARD_MODE_MERGED {
		return nil, fmt.Errorf("请选择逐条转发或合并转发")
	}
	result := make([]*pb.Message, 0, len(messages))
	seen := make(map[uint64]bool, len(messages))
	for _, message := range messages {
		if seen[message.SrvMsgId] {
			return nil, fmt.Errorf("不能重复选择同一条消息")
		}
		seen[message.SrvMsgId] = true
		m := proto.Clone(message).(*pb.Message)
		if mode == pb.ForwardMode_FORWARD_MODE_INDIVIDUAL && m.MsgType == pb.MsgType_MSG_TYPE_MENTION_TEXT {
			mention := new(pb.AtMsg)
			if err := sonic.Unmarshal(m.Body, mention); err != nil {
				return nil, fmt.Errorf("读取@消息正文失败: %w", err)
			}
			body, err := sonic.Marshal(&pb.TextMsg{Content: mention.Content})
			if err != nil {
				return nil, err
			}
			m.MsgType, m.Body = pb.MsgType_MSG_TYPE_TEXT, body
		}
		result = append(result, m)
	}
	// 使用实际普通消息JSON大小，包含bytes正文的Base64和消息元数据开销。
	raw, err := sonic.Marshal(&pb.MergeMsg{Items: result})
	if err != nil {
		return nil, err
	}
	if len(raw) > maxForwardSourceBytes {
		return nil, fmt.Errorf("转发内容合计不能超过512KiB，请减少所选消息")
	}
	return result, nil
}
