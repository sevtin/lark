package service

import (
	"context"
	"fmt"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	user "lark/pkg/proto/pb_user"

	"lark/pkg/constant"
	"lark/pkg/msgforward"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func (s *msgService) Forward(ctx context.Context, req *pb.ForwardReq) (*pb.ForwardResp, error) {
	resp := new(pb.ForwardResp)
	if err := requireUID(req); err != nil {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = err.Error()
		return resp, nil
	}

	done, err := s.priorReceipt(ctx, &mq.MsgCommand{Operation: &mq.MsgCommand_Forward{Forward: req}})
	if err != nil {
		if status.Code(err) == codes.FailedPrecondition {
			resp.Code = constant.MSG_RESULT_EPOCH_CHANGED
			resp.Msg = status.Convert(err).Message()
			return resp, nil
		}
		if status.Code(err) == codes.AlreadyExists {
			resp.Code = constant.MSG_RESULT_CONFLICT
			resp.Msg = status.Convert(err).Message()
			return resp, nil
		}
		return nil, err
	}
	if done {
		resp.Data = &pb.AcceptedData{RequestUuid: req.CliMsgId, Accepted: true}
		return resp, nil
	}

	access, profile, err := s.sendAccess(ctx, req.Uid, req.ConvId, req.ConvType, false)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		resp.Code = access.Code
		resp.Msg = access.Msg
		return resp, nil
	}
	if !msgpolicy.CanSend(access.Data, pb.MsgType_MSG_TYPE_MERGE_FORWARD) {
		resp.Code = constant.MSG_RESULT_PERMISSION_DENIED
		resp.Msg = msgpolicy.SendDeniedMessage(access.Data)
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
	messages, err = prepareForwardMessages(pb.ForwardMode_FORWARD_MODE_MERGED, messages)
	if err != nil {
		return &pb.ForwardResp{Code: constant.MSG_RESULT_INVALID_ARGUMENT, Msg: err.Error()}, nil
	}
	command := senderCommand(access.Data, profile)
	command.ForwardMessages = messages
	command.Operation = &mq.MsgCommand_Forward{Forward: req}
	data, err := s.enqueue(ctx, command)
	if err != nil {
		return nil, err
	}
	resp.Data = data
	return resp, nil
}

func (s *msgService) validateForwardItems(ctx context.Context, uid int64, items []*pb.ForwardItem) (int32, string, error) {
	_, code, message, err := s.resolveForwardItems(ctx, uid, items)
	return code, message, err
}

// resolveForwardItems 始终按可信身份读取源消息，不采信客户端正文。
func (s *msgService) resolveForwardItems(ctx context.Context, uid int64, items []*pb.ForwardItem) ([]*pb.Message, int32, string, error) {
	if len(items) == 0 || len(items) > msgforward.MaxSourceItems {
		return nil, constant.MSG_RESULT_INVALID_ARGUMENT, "转发源消息须为1至100条", nil
	}
	for _, item := range items {
		if item == nil || item.ConvId == 0 || item.SrvMsgId == 0 {
			return nil, constant.MSG_RESULT_INVALID_ARGUMENT, "转发定位字段不完整", nil
		}
	}
	type sourceResult struct {
		message *pb.Message
		code    int32
		msg     string
	}
	results := make([]sourceResult, len(items))
	queries, queryCtx := errgroup.WithContext(ctx)
	queries.SetLimit(forwardSourceQueryConcurrency)
	for index, item := range items {
		queries.Go(func() error {
			original, err := s.reader.lookupForward(queryCtx, uid, item)
			if err != nil {
				return err
			}
			message := original.Data
			if original.Code == 0 && msgpolicy.CanForward(message) {
				message, err = s.forwardDisplay(queryCtx, message)
				if err != nil {
					return err
				}
			}
			results[index] = sourceResult{message: message, code: original.Code, msg: original.Msg}
			return nil
		})
	}
	if err := queries.Wait(); err != nil {
		return nil, 0, "", err
	}
	messages := make([]*pb.Message, 0, len(items))
	for index, result := range results {
		if result.code != 0 {
			return nil, result.code, result.msg, nil
		}
		m := result.message
		if !msgpolicy.CanForward(m) || m.SrvMsgId != items[index].SrvMsgId {
			return nil, constant.MSG_RESULT_INVALID_ARGUMENT, "转发引用不匹配、已撤回或不支持该类型", nil
		}
		messages = append(messages, m)
	}
	return messages, 0, "", nil
}

// 源消息查询互不依赖，限制并发以保护权限RPC和数据库连接池。
const forwardSourceQueryConcurrency = 8

// forwardDisplay 保留原发送人和时间；私聊快照使用公开名称，避免转发个人备注。
func (s *msgService) forwardDisplay(ctx context.Context, source *pb.Message) (*pb.Message, error) {
	m := proto.Clone(source).(*pb.Message)
	m.CliMsgId = nil
	m.ReceiverUid, m.RootSeq, m.ReplySeq = 0, 0, 0
	m.VisibilityScope, m.UnreadMode = 0, 0
	if m.ConvType != constant.ConversationTypePrivate && m.SenderName != "" {
		return m, nil
	}
	response, err := s.users.SenderDisplay(ctx, &user.SenderDisplayReq{Uid: int64(m.SenderUid)})
	if err != nil {
		return nil, err
	}
	if response != nil && response.Code == constant.USER_RESULT_NOT_FOUND {
		m.SenderName = "用户"
		return m, nil
	}
	if response == nil || response.Code != 0 || response.GetData().GetUid() != int64(m.SenderUid) {
		return nil, fmt.Errorf("forward sender display mismatch")
	}
	m.SenderName = response.Data.Nickname
	if m.SenderAvatar == "" {
		m.SenderAvatar = response.Data.AvatarSmall
	}
	return m, nil
}
