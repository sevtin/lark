package service

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/pkg/constant"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func (s *msgService) MarkRead(ctx context.Context, req *pb.MarkReadReq) (*pb.MarkReadResp, error) {
	resp := new(pb.MarkReadResp)
	if err := requireUID(req); err != nil {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = err.Error()
		return resp, nil
	}

	done, err := s.priorReceipt(ctx, &mq.MsgCommand{Operation: &mq.MsgCommand_MarkRead{MarkRead: req}})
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
	committed, err := s.heads.CommittedSeq(ctx, req.ConvId)
	if err != nil {
		return nil, storageError(err)
	}
	if req.ReadSeq > committed {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = "已读水位超出已提交消息范围"
		return resp, nil
	}
	data, err := s.enqueue(ctx, &mq.MsgCommand{MemberVer: access.Data.MemberVer, ConvType: access.Data.ConvType, ReceiverUid: privateReceiver(access.Data, uint64(req.Uid)), Operation: &mq.MsgCommand_MarkRead{MarkRead: req}})
	if err != nil {
		return nil, err
	}
	resp.Data = data
	return resp, nil
}
