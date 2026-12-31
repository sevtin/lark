package service

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"lark/domain/cache"
	pb "lark/pkg/proto/pb_user"
)

func (s *userService) SenderDisplay(ctx context.Context, req *pb.SenderDisplayReq) (*pb.SenderDisplayResp, error) {
	if req.GetUid() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "trusted sender uid is required")
	}
	profile, err := cache.SenderDisplay(ctx, s.queries, req.Uid, s.profileRepo.SenderDisplay)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, status.Error(codes.NotFound, "sender profile not found")
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query sender display: %v", err)
	}
	return &pb.SenderDisplayResp{Data: profile}, nil
}
