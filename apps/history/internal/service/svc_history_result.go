package service

import (
	"context"
	"errors"
	"gorm.io/gorm"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_history"
)

// Result reads only the caller's durable command outcome. Membership is not
// required: leaving a group must not make the caller's pending outcome unknowable.
func (s *historyService) Result(ctx context.Context, req *pb.ResultReq) (*pb.ResultResp, error) {
	if req.Uid <= 0 {
		return &pb.ResultResp{Code: constant.MSG_RESULT_INVALID_ARGUMENT, Msg: "缺少可信身份"}, nil
	}
	epoch, err := s.dependencies.State.Epoch(ctx)
	if err != nil {
		return nil, storageError("read command result epoch", err)
	}
	if epoch != req.ExpectedServerEpoch {
		return &pb.ResultResp{Code: constant.MSG_RESULT_EPOCH_CHANGED, Msg: "服务端数据代次已变化"}, nil
	}
	data := &pb.ResultData{ServerEpoch: epoch, State: pb.CommandResultState_COMMAND_RESULT_UNKNOWN}
	receipt, err := s.dependencies.Receipts.Get(ctx, uint64(req.Uid), req.Operation, req.RequestUuid)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.ResultResp{Data: data}, nil
	}
	if err != nil {
		return nil, storageError("read durable command result", err)
	}
	if receipt.ConvId != req.ConvId {
		return &pb.ResultResp{Code: constant.MSG_RESULT_CONFLICT, Msg: "请求标识与会话不匹配"}, nil
	}
	data.State = pb.CommandResultState_COMMAND_RESULT_COMMITTED
	if receipt.ResultCode != 0 {
		data.State = pb.CommandResultState_COMMAND_RESULT_REJECTED
	}
	data.ResultCode, data.ResultMsg, data.MsgSeq, data.SrvMsgId = receipt.ResultCode, receipt.ResultMsg, receipt.MsgSeq, receipt.SrvMsgId
	return &pb.ResultResp{Data: data}, nil
}
