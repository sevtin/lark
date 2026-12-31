package service

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func (s *msgService) Update(ctx context.Context, req *pb.UpdateReq) (*pb.UpdateResp, error) {
	resp := new(pb.UpdateResp)
	if err := requireUID(req); err != nil {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = err.Error()
		return resp, nil
	}

	done, err := s.priorReceipt(ctx, &mq.MsgCommand{Operation: &mq.MsgCommand_Update{Update: req}})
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
		resp.Data = &pb.AcceptedData{RequestUuid: req.RequestUuid, Accepted: true}
		return resp, nil
	}

	access, err := s.routing.Access(ctx, req.Uid, req.ConvId, req.ConvType)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		resp.Code = access.Code
		resp.Msg = access.Msg
		return resp, nil
	}
	original, err := s.reader.lookup(ctx, &messageLookupReq{ConvType: req.ConvType, Uid: req.Uid, ConvId: req.ConvId, MsgSeq: req.MsgSeq})
	if err != nil {
		return nil, err
	}
	if original.Code != 0 {
		resp.Code = original.Code
		resp.Msg = original.Msg
		return resp, nil
	}
	if original.Data.SenderUid != uint64(req.Uid) {
		resp.Code = constant.MSG_RESULT_PERMISSION_DENIED
		resp.Msg = "只能操作本人发送的消息"
		return resp, nil
	}
	if original.Data.ChangeSeq != req.ExpectedChangeSeq {
		resp.Code = constant.MSG_RESULT_CONFLICT
		resp.Msg = "消息版本已变化"
		return resp, nil
	}
	if original.Data.MsgType != pb.MsgType_MSG_TYPE_TEXT {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = "仅支持编辑普通文本"
		return resp, nil
	}
	if _, _, err := msgpolicy.Body(original.Data.MsgType, req.Body); err != nil {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = err.Error()
		return resp, nil
	}
	if !msgpolicy.CanSend(access.Data, original.Data.MsgType) {
		resp.Code = constant.MSG_RESULT_PERMISSION_DENIED
		resp.Msg = msgpolicy.SendDeniedMessage(access.Data)
		return resp, nil
	}
	data, err := s.enqueue(ctx, &mq.MsgCommand{MemberVer: access.Data.MemberVer, ConvType: access.Data.ConvType, Operation: &mq.MsgCommand_Update{Update: req}})
	if err != nil {
		return nil, err
	}
	resp.Data = data
	return resp, nil
}
