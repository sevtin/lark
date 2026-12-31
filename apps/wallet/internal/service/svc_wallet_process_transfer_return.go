package service

import (
	"context"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_wallet"
)

func (s *walletService) ProcessTransferReturn(ctx context.Context, req *pb.ProcessTransferReturnReq) (*pb.ProcessTransferReturnResp, error) {
	if req.GetTransferId() == 0 {
		return &pb.ProcessTransferReturnResp{Code: constant.WalletResultInvalid, Msg: "转账ID无效"}, nil
	}
	outcome, _, err := s.returnTransfer(ctx, req.TransferId, 0, false)
	if err != nil {
		return nil, storageFailure("process transfer return", err)
	}
	return &pb.ProcessTransferReturnResp{Data: &pb.ReturnResultData{Outcome: outcome}}, nil
}
