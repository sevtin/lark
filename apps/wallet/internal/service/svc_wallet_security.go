package service

import (
	"context"

	pb "lark/pkg/proto/pb_wallet"
)

func (s *walletService) Security(ctx context.Context, req *pb.SecurityReq) (*pb.SecurityResp, error) {
	response, err := s.Detail(ctx, &pb.DetailReq{Uid: req.GetUid(), SessionId: req.GetSessionId()})
	if err != nil {
		return nil, err
	}
	return &pb.SecurityResp{Code: response.Code, Msg: response.Msg, Data: response.Data}, nil
}
