package service

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_red"
	"lark/pkg/walletledger"
)

func (s *redService) Result(ctx context.Context, req *pb.ResultReq) (*pb.ResultResp, error) {
	resp := &pb.ResultResp{Data: &pb.SendData{RequestState: constant.WalletRequestUnknown}}
	if req.GetUid() <= 0 || !walletledger.ValidRequestID(req.RequestId) {
		resp.Code, resp.Msg = constant.WalletResultInvalid, "原请求参数无效"
		return resp, nil
	}
	row, err := s.d.Envelopes.ByRequest(ctx, uint64(req.Uid), req.RequestId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("query original envelope result", err)
	}
	resp.Data = &pb.SendData{RequestState: constant.WalletRequestCommitted, EnvelopeId: row.EnvelopeId, ExpiresTs: row.ExpiresTs, Status: row.Status}
	return resp, nil
}
