package service

import (
	"context"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	pb "lark/pkg/proto/pb_user"
)

func (s *userService) IssueWsToken(ctx context.Context, req *pb.IssueWsTokenReq) (*pb.IssueWsTokenResp, error) {
	token, err := s.wsTokens.Issue(req.Uid, req.Platform)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "encrypt websocket credential: %v", err)
	}
	return &pb.IssueWsTokenResp{Msg: "成功", Data: token}, nil
}
