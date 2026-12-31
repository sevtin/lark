package service

import (
	"context"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/apps/internal/convaccess"
	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func (s *msgService) Send(ctx context.Context, req *pb.SendReq) (*pb.SendResp, error) {
	resp := new(pb.SendResp)
	if err := requireUID(req); err != nil {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = err.Error()
		return resp, nil
	}

	if req.ConvType == constant.ConversationTypePrivate && len(req.VisibleUids) > 0 {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = "私聊不支持设置消息可见范围"
		return resp, nil
	}

	done, err := s.priorReceipt(ctx, &mq.MsgCommand{Operation: &mq.MsgCommand_Send{Send: req}})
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

	uids, all, err := msgpolicy.Body(req.MsgType, req.Body)
	if err != nil {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = err.Error()
		return resp, nil
	}
	if len(uids) > 0 && req.ConvType != constant.ConversationTypeGroup {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = "仅群聊支持@成员"
		return resp, nil
	}
	targetsValid := true
	targets := append(append([]uint64{}, uids...), req.VisibleUids...)
	if len(targets) > 0 {
		seen := map[uint64]bool{}
		unique := make([]uint64, 0, len(targets))
		for _, uid := range targets {
			if !seen[uid] {
				seen[uid] = true
				unique = append(unique, uid)
			}
		}
		if len(unique) > convaccess.MaxExplicitMemberTargets {
			resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
			resp.Msg = fmt.Sprintf("显式目标成员总数超过%d", convaccess.MaxExplicitMemberTargets)
			return resp, nil
		}
		members, err := s.routing.ValidateMembers(ctx, req.Uid, req.ConvId, req.ConvType, unique)
		if err != nil {
			return nil, err
		}
		if members.Code != 0 {
			resp.Code = members.Code
			resp.Msg = members.Msg
			return resp, nil
		}
		for _, member := range members.Members {
			delete(seen, member.GetMemberUid())
		}
		targetsValid = len(members.Members) == len(unique) && len(seen) == 0
	}
	// 目标可能刚入群。校验名单后再取成员版本，避免 relay 命中不含新成员的旧快照。
	access, profile, err := s.sendAccess(ctx, req.Uid, req.ConvId, req.ConvType, all)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		resp.Code = access.Code
		resp.Msg = access.Msg
		return resp, nil
	}
	if !msgpolicy.CanSend(access.Data, req.MsgType) {
		resp.Code = constant.MSG_RESULT_PERMISSION_DENIED
		resp.Msg = msgpolicy.SendDeniedMessage(access.Data)
		return resp, nil
	}
	if all && (access.Data.ConvType != constant.ConversationTypeGroup || !access.Data.CanMentionAll) {
		resp.Code = constant.MSG_RESULT_PERMISSION_DENIED
		resp.Msg = "没有@所有人权限"
		return resp, nil
	}
	if !targetsValid {
		resp.Code = constant.MSG_RESULT_PERMISSION_DENIED
		resp.Msg = "指定目标包含无效成员"
		return resp, nil
	}
	if len(req.VisibleUids) > 0 {
		allowed := map[uint64]bool{uint64(req.Uid): true}
		for _, uid := range req.VisibleUids {
			allowed[uid] = true
		}
		for _, uid := range uids {
			if !allowed[uid] {
				resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
				resp.Msg = "@目标不在可见范围内"
				return resp, nil
			}
		}
	}
	for _, seq := range []uint64{req.RootSeq, req.ReplySeq} {
		if seq > 0 {
			original, err := s.reader.lookup(ctx, &messageLookupReq{ConvType: req.ConvType, Uid: req.Uid, ConvId: req.ConvId, MsgSeq: seq})
			if err != nil {
				return nil, err
			}
			if original.Code != 0 {
				resp.Code = original.Code
				resp.Msg = original.Msg
				return resp, nil
			}
			if msgpolicy.IsFunding(original.Data.MsgType) {
				resp.Code, resp.Msg = constant.MSG_RESULT_INVALID_ARGUMENT, "资金消息不能作为回复或引用目标"
				return resp, nil
			}
		}
	}
	command := senderCommand(access.Data, profile)
	command.Operation = &mq.MsgCommand_Send{Send: req}
	data, err := s.enqueue(ctx, command)
	if err != nil {
		return nil, err
	}
	resp.Data = data
	return resp, nil
}
