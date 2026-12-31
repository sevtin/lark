package service

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/domain/repo"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

func (s *userService) Config(ctx context.Context, req *pb.ConfigReq) (*pb.ConfigResp, error) {
	cfg, err := s.configRepo.Get(ctx, req.Uid)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.ConfigResp{Code: constant.USER_RESULT_NOT_FOUND, Msg: "用户配置不存在"}, nil
		}
		return nil, status.Errorf(codes.Internal, "query user config: %v", err)
	}
	return &pb.ConfigResp{Msg: "成功", Data: cfg}, nil
}
