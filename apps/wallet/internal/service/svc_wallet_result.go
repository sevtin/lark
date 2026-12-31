package service

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_wallet"
	"lark/pkg/walletledger"
)

const (
	resultRecharge   uint32 = 1
	resultWithdrawal uint32 = 2
	resultTransfer   uint32 = 3
)

func (s *walletService) Result(ctx context.Context, req *pb.ResultReq) (*pb.ResultResp, error) {
	resp := &pb.ResultResp{Data: &pb.MutationData{RequestState: constant.WalletRequestUnknown}}
	if req.GetUid() <= 0 || !walletledger.ValidRequestID(req.RequestId) {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "查单参数无效"
		return resp, nil
	}
	switch req.Operation {
	case resultRecharge:
		row, err := s.d.Orders.ByRequest(ctx, uint64(req.Uid), req.RequestId)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return resp, nil
		}
		if err != nil {
			return nil, storageFailure("query original recharge", err)
		}
		resp.Data = &pb.MutationData{RequestState: constant.WalletRequestCommitted, BizId: row.OrderId, Status: row.Status, Amount: row.PayableAmount}
	case resultWithdrawal:
		row, err := s.d.Withdrawals.ByRequest(ctx, uint64(req.Uid), req.RequestId)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return resp, nil
		}
		if err != nil {
			return nil, storageFailure("query original withdrawal", err)
		}
		resp.Data = &pb.MutationData{RequestState: constant.WalletRequestCommitted, BizId: row.WithdrawalId, Status: constant.WalletRequestCommitted, Amount: row.Amount}
	case resultTransfer:
		row, err := s.d.Transfers.ByRequest(ctx, uint64(req.Uid), req.RequestId)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return resp, nil
		}
		if err != nil {
			return nil, storageFailure("query original transfer", err)
		}
		resp.Data = transferResult(row)
	default:
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "未知资金操作类型"
	}
	return resp, nil
}
